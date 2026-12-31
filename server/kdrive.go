package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// kDrive is the storage of Infomaniak, by its API: https://developer.infomaniak.com/docs/api. Everything there has a number, and no path:
// clouds.go finds the number that a path has. How to read it comes from GameFlex (MIT), where it was tried on a real drive: WebDAV is only
// open to the offers for companies, what may pass is asked again once, and the kind of an entry has had more than one name.
type kDrive struct {
	token  string
	number int64
	client *http.Client
}

var kDriveAPI = "https://api.infomaniak.com" // only the tests change it

const (
	kRoot     = 1
	kPage     = 1000 // the most in one answer
	kMostSent = 10_000
	ofFiles   = "application/octet-stream"
	kWait     = 10 * time.Second // after too many questions, when it does not say for how long
)

type kFile struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Kind      string `json:"file_type"`
	Directory bool   `json:"is_directory"`
	Size      int64  `json:"size"`
	Modified  int64  `json:"last_modified_at"` // seconds
	Status    string `json:"status"`
	Path      string `json:"path"` // only in a search
}

func (f kFile) folder() bool {
	return f.Directory || f.Type == "dir" || f.Type == "directory" || f.Kind == "dir" || f.Kind == "directory"
}

// kSpace is a drive as a whole.
type kSpace struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Total uint64 `json:"size"`
	Used  uint64 `json:"used_size"`
}

var (
	errCloudSilent = errors.New("the cloud does not answer")
	errUploadLost  = errors.New("the cloud has forgotten this upload")
	errCloudDenied = permanent("permission denied")
	errCloudToken  = permanent("the cloud refuses the token: give it a new one")
)

// kRefusals are those with a sentence of their own. The others are told as the cloud says them.
var kRefusals = map[string]error{
	"access_denied":                         errCloudDenied,
	"forbidden_error":                       errCloudDenied,
	"upload_destination_not_writable_error": errCloudDenied,
	"can_not_create_file_here_error":        errCloudDenied,
	"object_not_found":                      errNotThere,
	"upload_destination_not_found_error":    errNotThere,
	"conflict_error":                        permanent("this name already exists"),
	"file_already_exists_error":             permanent("this name already exists"),
	"invalid_file_name_error":               permanent("invalid name"),
	"quota_exceeded_error":                  permanent("not enough space left in this cloud"),
	"lock_error":                            permanent("this file is locked in the cloud"),
	"drive_is_in_maintenance_error":         errCloudSilent,
	"upload_error":                          errCloudSilent,
	"upload_not_terminated_error":           errCloudSilent,
	"invalid_upload_token_error":            errUploadLost,
	"range_not_satisfiable_error":           errChanged,
}

type question struct {
	method  string
	address string // from the "/" of the API, or a whole one
	query   url.Values
	body    func() io.Reader // made anew for each try
	size    int64            // of the body
	kind    string           // of the body, or of what is asked for
	from    int64            // the first byte wanted
}

// envelope is around every answer.
type envelope[T any] struct {
	Result string   `json:"result"`
	Data   T        `json:"data"`
	Cursor string   `json:"cursor"`
	More   bool     `json:"has_more"`
	Error  kProblem `json:"error"`
}

type kProblem struct {
	Code        string          `json:"code"`
	Description string          `json:"description"`
	Parts       json.RawMessage `json:"errors"` // what is wrong with each part of the question, whose form is not always the same
}

// order is a question that has something done.
func order(address string, value any) question {
	data, _ := json.Marshal(value)

	return question{method: "POST", address: address, body: func() io.Reader { return bytes.NewReader(data) }, size: int64(len(data)), kind: "application/json"}
}

// bytesTo is one that brings a file, or a piece of it.
func bytesTo(address string, query url.Values, size int64, body func() io.Reader) question {
	return question{method: "POST", address: address, query: query, body: body, size: size, kind: ofFiles}
}

// tell asks, and reads the answer. What may pass is asked once more: a folder with all that is below takes hundreds of questions, and
// one hiccup must not lose them all. Who sends a file does that by itself.
func tell[T any](ctx context.Context, k *kDrive, q question) (answer envelope[T], err error) {
	for tried := 0; tried < 2; tried++ {
		if tried > 0 && (q.kind == ofFiles || !patience(ctx, time.Second)) {
			break
		}
		var response *http.Response

		if response, err = k.open(ctx, q); err != nil {
			if errors.Is(err, errCloudSilent) {
				continue
			}

			return answer, err
		}
		answer = envelope[T]{}
		data, failed := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
		response.Body.Close()

		if failed != nil || json.Unmarshal(data, &answer) != nil {
			err = errCloudSilent
			continue
		}

		if answer.Result == "error" {
			return answer, refused(q, http.StatusBadRequest, answer.Error)
		}

		return answer, nil
	}

	return answer, err
}

// patience waits, and says whether whoever asked still does.
func patience(ctx context.Context, long time.Duration) bool {
	if end, limited := ctx.Deadline(); limited && time.Until(end) < long {
		return false
	}

	select {
	case <-ctx.Done():
		return false
	case <-time.After(long):
		return true
	}
}

// open gives the answer still to be read. When the cloud finds that there are too many questions it says how long to wait: a copy does,
// and a phone too if that is short.
func (k *kDrive) open(ctx context.Context, q question) (*http.Response, error) {
	address := q.address

	if strings.HasPrefix(address, "/") {
		address = kDriveAPI + address
	}

	if len(q.query) > 0 {
		address += "?" + q.query.Encode()
	}

	for {
		request, err := http.NewRequestWithContext(ctx, q.method, address, nil)
		if err != nil {
			return nil, errCloudSilent
		}

		if q.body != nil && q.size > 0 {
			request.Body, request.ContentLength = io.NopCloser(q.body()), q.size
			request.Header.Set("Content-Type", q.kind)
		}

		if q.kind == ofFiles {
			request.Header.Set("Accept-Encoding", "identity") // compressed on the way, its size would not be known
		}

		if q.from > 0 {
			request.Header.Set("Range", fmt.Sprintf("bytes=%d-", q.from))
		}
		request.Header.Set("Authorization", "Bearer "+k.token)
		request.Header.Set("User-Agent", "Portolan")
		response, err := k.client.Do(request)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errCloudSilent
		}

		if response.StatusCode < 300 {
			return response, nil
		}
		var why envelope[json.RawMessage]
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))
		response.Body.Close()
		json.Unmarshal(data, &why)

		if response.StatusCode != http.StatusTooManyRequests {
			return nil, refused(q, response.StatusCode, why.Error)
		}
		wait := kWait

		if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds >= 0 {
			wait = min(time.Duration(seconds)*time.Second, 5*time.Minute)
		}

		if !patience(ctx, wait) {
			return nil, permanent("the cloud asks to wait a little")
		}
	}
}

func refused(q question, status int, why kProblem) error {
	code := why.Code

	switch {
	case status == http.StatusUnauthorized:
		return errCloudToken
	case kRefusals[code] != nil:
		return kRefusals[code]
	case status == http.StatusForbidden:
		return errCloudDenied
	case status == http.StatusNotFound:
		return errNotThere
	case status == http.StatusRequestedRangeNotSatisfiable:
		return errChanged
	case status >= 500:
		return errCloudSilent
	}

	// Nobody has seen this one yet: the journal of the container keeps all of it, but for the number of an upload, which opens it.
	log.Printf("kDrive refuses %s %s: %d %s %q %.600s", q.method, regexp.MustCompile(`/session/[^/]{12,}`).ReplaceAllString(q.address, "/session/..."), status, code, why.Description, why.Parts)
	description := deviceName(why.Description)

	if description == "" {
		description = code
	}

	return permanent("the cloud refuses: " + description)
}

func (k *kDrive) path(version int, more ...any) string {
	path := fmt.Sprintf("/%d/drive/%d", version, k.number)

	for _, one := range more {
		path += "/" + url.PathEscape(fmt.Sprint(one))
	}

	return path
}

// drives are those that a token opens. It may be good for the files only, and not say whose it is: the owner then gives the number.
func (k *kDrive) drives(ctx context.Context) ([]kSpace, error) {
	accounts, err := tell[[]struct {
		ID int64 `json:"id"`
	}](ctx, k, question{method: "GET", address: "/1/accounts"})
	if err != nil {
		return nil, err
	}
	all := []kSpace{}

	for _, account := range accounts.Data {
		found, err := tell[[]kSpace](ctx, k, question{method: "GET", address: "/2/drive", query: url.Values{"account_id": {strconv.FormatInt(account.ID, 10)}}})
		if errors.Is(err, errCloudSilent) || errors.Is(err, errCloudToken) {
			return nil, err
		}
		all = append(all, found.Data...) // nothing for an account without a drive
	}

	return all, nil
}

func (k *kDrive) space(ctx context.Context) (kSpace, error) {
	found, err := tell[kSpace](ctx, k, question{method: "GET", address: k.path(2)})

	return found.Data, err
}

func (k *kDrive) list(ctx context.Context, folder int64) ([]kFile, error) {
	all, query := []kFile{}, url.Values{"limit": {strconv.Itoa(kPage)}}

	for {
		page, err := tell[[]kFile](ctx, k, question{method: "GET", address: k.path(3, "files", folder, "files"), query: query})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Data...)

		if len(all) > mostNodes {
			return nil, permanent("too many files at once")
		}

		if !page.More || page.Cursor == "" || page.Cursor == query.Get("cursor") {
			return all, nil
		}
		query.Set("cursor", page.Cursor)
	}
}

func (k *kDrive) search(ctx context.Context, folder int64, text string) (envelope[[]kFile], error) {
	return tell[[]kFile](ctx, k, question{method: "GET", address: k.path(3, "files", "search"),
		query: url.Values{"query": {text}, "directory_id": {strconv.FormatInt(folder, 10)}, "depth": {"unlimited"}, "with": {"path"}, "query_scope": {"filename"}, "limit": {strconv.Itoa(maxFound)}}})
}

// measure counts all that is below a folder.
func (k *kDrive) measure(ctx context.Context, folder int64) (size int64, files, folders int, more bool, err error) {
	deep := url.Values{"depth": {"unlimited"}}
	sum, err := tell[struct{ Size int64 }](ctx, k, question{method: "GET", address: k.path(2, "files", folder, "sizes"), query: deep})
	if err != nil {
		return 0, 0, 0, false, err
	}
	count, err := tell[struct{ Files, Directories int }](ctx, k, question{method: "GET", address: k.path(3, "files", folder, "count"), query: deep})

	return sum.Data.Size, count.Data.Files, count.Data.Directories, false, err
}

func (k *kDrive) mkdir(ctx context.Context, in int64, name string) (kFile, error) {
	made, err := tell[kFile](ctx, k, order(k.path(3, "files", in, "directory"), map[string]string{"name": name}))

	return made.Data, err
}

func (k *kDrive) rename(ctx context.Context, file int64, name string) error {
	_, err := tell[json.RawMessage](ctx, k, order(k.path(2, "files", file, "rename"), map[string]string{"name": name}))

	return err
}

// trash is that of the cloud, which has its own rules for how long things stay there.
func (k *kDrive) trash(ctx context.Context, file int64) error {
	_, err := tell[json.RawMessage](ctx, k, question{method: "DELETE", address: k.path(2, "files", file)})

	return err
}

// carry moves or copies inside the drive, where a name already taken becomes another.
func (k *kDrive) carry(ctx context.Context, how string, file, to int64) error {
	_, err := tell[json.RawMessage](ctx, k, order(k.path(3, "files", file, how, to), map[string]string{"conflict": "rename"}))

	return err
}

// read opens a file from one of its bytes to its end.
func (k *kDrive) read(ctx context.Context, file, from int64) (*http.Response, error) {
	response, err := k.open(ctx, question{method: "GET", address: k.path(2, "files", file, "download"), kind: ofFiles, from: from})
	if err != nil {
		return nil, err
	}

	return startingAt(response, from)
}

// startingAt leaves out the beginning, when a cloud sends all of a file though less was asked for.
func startingAt(response *http.Response, from int64) (*http.Response, error) {
	if from > 0 && response.StatusCode != http.StatusPartialContent {
		if _, err := io.CopyN(io.Discard, response.Body, from); err != nil {
			response.Body.Close()

			return nil, errCloudSilent
		}
		response.ContentLength -= from
	}

	return response, nil
}

// pieces says whether a large file can go in several, side by side.
func (k *kDrive) pieces() bool { return true }

func (k *kDrive) same(f kFile, t target) bool { return f.Size == t.size && f.Modified == t.when() }

// target is what a new file will be there.
type target struct {
	folder   int64
	name     string
	size     int64
	modified time.Time
	mark     string    // the same for the same upload, which is then never there twice
	changed  time.Time // the last change of any kind of a file of this server: no program can choose that date
}

func (t target) when() int64 { return max(0, t.modified.Unix()) }

// upload sends a small file at once.
func (k *kDrive) upload(ctx context.Context, t target, body func() io.Reader) (kFile, error) {
	query := url.Values{"directory_id": {strconv.FormatInt(t.folder, 10)}, "file_name": {t.name}, "conflict": {"rename"}, "client_token": {"portolan-" + t.mark}, // from 16 to 36 characters

		"total_size": {strconv.FormatInt(t.size, 10)}}

	if t.when() > 0 {
		query.Set("last_modified_at", strconv.FormatInt(t.when(), 10))
	}
	made, err := tell[kFile](ctx, k, bytesTo(k.path(3, "upload"), query, t.size, body))

	return made.Data, err
}

// begin opens the upload of a large file, in pieces that may come in any order. The cloud keeps it for four hours.
func (k *kDrive) begin(ctx context.Context, t target, pieces int) (address string, err error) {
	wanted := map[string]any{"directory_id": t.folder, "file_name": t.name, "conflict": "rename", "total_size": t.size, "total_chunks": pieces}

	if t.when() > 0 {
		wanted["last_modified_at"] = t.when()
	}
	begun, err := tell[struct {
		Token   string `json:"token"`
		Address string `json:"upload_url"`
	}](ctx, k, order(k.path(3, "upload", "session", "start"), wanted))
	if err != nil {
		return "", err
	}

	if begun.Data.Token == "" {
		return "", errCloudSilent
	}
	session := k.path(3, "upload", "session", begun.Data.Token)
	host, err := url.Parse(begun.Data.Address)

	switch {
	case err != nil || begun.Data.Address == "":
		return session, nil
	case !k.ours(host): // the token goes there
		return "", permanent("the cloud refuses: " + deviceName(host.Host))
	}

	return host.Scheme + "://" + host.Host + session, nil
}

// ours says whether an address is one of the same company.
func (k *kDrive) ours(address *url.URL) bool {
	api, _ := url.Parse(kDriveAPI)

	return address.Host == api.Host && address.Scheme == api.Scheme || address.Scheme == "https" && strings.HasSuffix(address.Hostname(), ".infomaniak.com")
}

func (k *kDrive) piece(ctx context.Context, session string, number int, size int64, body func() io.Reader) error {
	sent, err := tell[struct{ Status string }](ctx, k, bytesTo(session+"/chunk",
		url.Values{"chunk_number": {strconv.Itoa(number)}, "chunk_size": {strconv.FormatInt(size, 10)}}, size, body))

	if err == nil && sent.Data.Status == "error" {
		err = errCloudSilent
	}

	return err
}

// ofAPI is an upload as the API itself names it, and not the machine that takes its pieces.
func ofAPI(session string) string { return session[max(0, strings.Index(session, "/3/drive/")):] }

// cancel gives up an upload, which would otherwise stay open for four hours.
func (k *kDrive) cancel(ctx context.Context, session string) error {
	_, err := tell[json.RawMessage](ctx, k, question{method: "DELETE", address: ofAPI(session)})

	return err
}

func (k *kDrive) finish(ctx context.Context, session string) (kFile, error) {
	made, err := tell[struct{ File kFile }](ctx, k, question{method: "POST", address: ofAPI(session) + "/finish"})

	return made.Data.File, err
}
