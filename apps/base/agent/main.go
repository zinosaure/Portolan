// The agent runs beside one application, in the container of that application. It gives it a screen that nobody sees, films it for the phone,
// and does what the phone's fingers do. Only the server of Portolan speaks to it, on a network that the two share, with a key.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}

// account gives a name and a home to the number that this runs as: many programs do not begin without. See the Dockerfile.
func account() {
	home, id, group := env("HOME", "/tmp"), os.Getuid(), os.Getgid()

	if err := os.MkdirAll(home, 0o700); err != nil {
		log.Print(err)
	}

	for file, line := range map[string]string{"passwd": fmt.Sprintf("me:x:%d:%d:me:%s:/bin/bash\n", id, group, home), "group": fmt.Sprintf("me:x:%d:\n", group)} {
		if err := os.WriteFile("/var/lib/extrausers/"+file, []byte(line), 0o644); err != nil {
			log.Print(err)
		}
	}
}

// takeAway tells a program that is not there from one that could not be deleted.
func (h *house) takeAway(w http.ResponseWriter, r *http.Request) {
	err := h.remove(r.URL.Query().Get("program"))

	switch {
	case errors.Is(err, errNoProgram):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		log.Print(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func main() {
	log.SetFlags(0)
	key := os.Getenv("PORTOLAN_APPS_KEY")
	os.Unsetenv("PORTOLAN_APPS_KEY") // the application has no use for it

	if len(key) < 16 {
		log.Fatal("PORTOLAN_APPS_KEY is missing or too short: launch.sh makes one")
	}
	account()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	idle, err := strconv.Atoi(env("APP_IDLE", "120"))
	if err != nil || idle < 0 {
		log.Fatal("APP_IDLE is a number of minutes, or 0")
	}
	h := &house{ctx: ctx, name: env("APP_NAME", "Application"), kind: os.Getenv("APP_KIND"), command: env("APP_COMMAND", "xmessage Portolan"), folder: os.Getenv("APP_FOLDER"),
		holds: os.Getenv("APP_HOLDS"), idle: time.Duration(idle) * time.Minute, stages: map[string]*stage{}}

	if h.folder != "" {
		os.MkdirAll(h.folder, 0o700)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"holds": h.holds, "programs": h.about()})
	})
	mux.HandleFunc("POST /close", func(w http.ResponseWriter, r *http.Request) {
		if s, err := h.stage(r.URL.Query().Get("program")); err == nil {
			s.close()
		}
	})
	mux.HandleFunc("POST /remove", h.takeAway)
	mux.HandleFunc("GET /stream", func(w http.ResponseWriter, r *http.Request) {
		s, err := h.stage(r.URL.Query().Get("program"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}
		s.serve(w, r)
	})
	server := &http.Server{Addr: env("APP_LISTEN", ":8090"), ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Key")), []byte(key)) != 1 {
			http.Error(w, "refused", http.StatusUnauthorized)

			return
		}
		mux.ServeHTTP(w, r)
	})}
	go func() {
		<-ctx.Done()
		h.close()
		server.Close()
	}()
	log.Printf("%s, waiting for a phone", h.name)

	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
