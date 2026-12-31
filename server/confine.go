package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"
)

// A program that reads untrusted files runs through this one, called again as "confined": it gives up everything but
// the files and the folder it was handed, for good, then becomes that program. The kernel does it, without any
// privilege: Landlock for the files, a filter of system calls for the network. Neither can be undone from inside.
const (
	sevenZip = "/usr/local/bin/7zz" // the official one, see the Dockerfile
	ffmpeg   = "/usr/bin/ffmpeg"
	ffprobe  = "/usr/bin/ffprobe"

	// Told to our own second self through its environment.
	confinedReads = "CONFINED_READS" // how many files it may read, given from descriptor 5 on
	confinedTools = "CONFINED_TOOLS" // a folder it may also read
	confinedPort  = "CONFINED_PORT"  // the only one it may connect to
	confinedGraph = "CONFINED_GRAPH" // whether it may use the graphics card

	createRuleset = 444 // x86-64
	addRule       = 445
	restrictSelf  = 446
	noNewPrivs    = 38 // prctl
	setFilter     = 22

	execute     = 1 << 0
	writeFile   = 1 << 1
	readFile    = 1 << 2
	readDir     = 1 << 3
	allAccess   = 1<<13 - 1 // of the first version; the later ones add rename, truncate and device control
	moveAccess  = 1 << 13
	truncAccess = 1 << 14
	ioctlAccess = 1 << 15
)

// confinement is what a program is left with.
type confinement struct {
	source *os.Root // descriptor 3: only a way to name the files of `reads`, not a right to read the folder
	reads  []string // names in the source
	target *os.Root
	to     string // folder of the target it may fill, where it starts: descriptor 4
	graph  bool
}

// confined prepares a program. What it is given closes with the returned function, once it has started.
func confined(ctx context.Context, program string, c confinement, args ...string) (*exec.Cmd, func(), error) {
	nowhere, err := os.Open("/dev/null")
	if err != nil {
		return nil, nil, err
	}
	files := []*os.File{nowhere, nowhere}
	done := func() {
		nowhere.Close()

		for _, f := range files {
			f.Close()
		}
	}
	fail := func(err error) (*exec.Cmd, func(), error) {
		done()

		return nil, nil, explain(err)
	}

	if c.source != nil {
		folder, err := c.source.Open(".")
		if err != nil {
			return fail(err)
		}
		files[0] = folder

		for _, name := range c.reads {
			file, err := exactly(c.source, name, os.O_RDONLY, 0)
			if err != nil {
				return fail(err)
			}
			files = append(files, file)
		}
	}

	if c.target != nil {
		folder, err := exactly(c.target, c.to, os.O_RDONLY, 0)
		if err != nil {
			return fail(err)
		}
		files[1] = folder
	}
	command := exec.CommandContext(ctx, "/proc/self/exe", append([]string{"confined", program}, args...)...)
	command.ExtraFiles = files
	command.Env = []string{"LC_ALL=C.UTF-8", confinedReads + "=" + strconv.Itoa(len(files)-2)}

	if c.graph {
		command.Env = append(command.Env, confinedGraph+"=1", "MESA_SHADER_CACHE_DISABLE=true")
	}

	return command, done, nil
}

// becomeConfined never returns when it succeeds.
func becomeConfined(program string, args []string) error {
	runtime.LockOSThread() // the restriction is the thread's, and exec keeps it
	version, _, code := syscall.Syscall(createRuleset, 0, 0, 1)
	if code != 0 {
		return fmt.Errorf("landlock: %w", code)
	}
	files, network := uint64(allAccess), uint64(0)

	if version >= 2 {
		files |= moveAccess
	}

	if version >= 3 {
		files |= truncAccess
	}

	if version >= 4 {
		network = 3 // listening and connecting
	}

	if version >= 5 {
		files |= ioctlAccess
	}
	rules := [2]uint64{files, network}
	size := unsafe.Sizeof(rules)

	if version < 4 {
		size = 8
	}
	set, _, code := syscall.Syscall(createRuleset, uintptr(unsafe.Pointer(&rules)), size, 0)
	if code != 0 {
		return fmt.Errorf("landlock: %w", code)
	}
	allow := func(fd int, access uint64) error {
		var info syscall.Stat_t

		if err := syscall.Fstat(fd, &info); err != nil {
			return err
		}

		if info.Mode&syscall.S_IFMT != syscall.S_IFDIR { // the rest means nothing for a file, and is refused
			access &= execute | writeFile | readFile | truncAccess | ioctlAccess
		}
		rule := struct {
			access uint64
			fd     int32
		}{access & files, int32(fd)}

		if _, _, code := syscall.Syscall6(addRule, set, 1, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); code != 0 {
			return fmt.Errorf("landlock: %w", code)
		}

		return nil
	}
	const use = execute | readFile | readDir
	needed, wished := map[string]uint64{program: execute | readFile}, map[string]uint64{}

	switch program { // these come in many pieces, unlike 7-Zip
	case ffmpeg, ffprobe:
		needed["/usr/lib"], needed["/lib"] = use, use
	case python: // it calls ffmpeg, and deno for the scripts of YouTube
		needed["/usr"], needed["/lib"], needed["/etc"] = use, use, readFile|readDir
		needed["/dev/null"], needed["/dev/urandom"] = readFile|writeFile, readFile
	}

	if tools := os.Getenv(confinedTools); tools != "" {
		needed[tools] = readFile | readDir
	}

	if os.Getenv(confinedGraph) != "" {
		needed["/dev/dri"] = readFile | writeFile | readDir | ioctlAccess
		// Which card it is, and what is known of it.
		for _, name := range []string{"/sys/dev/char", "/sys/devices", "/usr/share/libdrm", "/usr/share/drirc.d", "/etc/drirc"} {
			wished[name] = readFile | readDir
		}
	}

	for _, names := range []map[string]uint64{needed, wished} {
		for name, access := range names {
			at, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
			if err != nil {
				if _, optional := wished[name]; optional {
					continue
				}

				return err
			}
			if err := allow(at, access); err != nil {
				return err
			}
		}
	}
	reads, _ := strconv.Atoi(os.Getenv(confinedReads))

	for fd := 5; fd < 5+reads; fd++ {
		if err := allow(fd, readFile); err != nil {
			return err
		}
		syscall.CloseOnExec(fd) // it opens them by their names
	}
	var target syscall.Stat_t

	if err := syscall.Fstat(4, &target); err != nil {
		return err
	}

	if target.Mode&syscall.S_IFMT == syscall.S_IFDIR { // otherwise /dev/null: nothing to fill
		if err := allow(4, files&^ioctlAccess); err != nil {
			return err
		}
		if err := syscall.Fchdir(4); err != nil {
			return err
		}
	}
	port, _ := strconv.ParseUint(os.Getenv(confinedPort), 10, 16)
	if port > 0 && version >= 4 {
		rule := [2]uint64{2, port} // connecting
		if _, _, code := syscall.Syscall6(addRule, set, 2, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); code != 0 {
			return fmt.Errorf("landlock: %w", code)
		}
	}

	for _, name := range []string{confinedReads, confinedTools, confinedPort, confinedGraph} {
		os.Unsetenv(name)
	}
	// When memory runs out, the kernel takes this one rather than the server.
	os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)

	if _, _, code := syscall.Syscall6(syscall.SYS_PRCTL, noNewPrivs, 1, 0, 0, 0, 0); code != 0 {
		return fmt.Errorf("landlock: %w", code)
	}

	if _, _, code := syscall.Syscall(restrictSelf, set, 0, 0); code != 0 {
		return fmt.Errorf("landlock: %w", code)
	}
	if err := noNetwork(port > 0); err != nil {
		return err
	}

	return syscall.Exec(program, append([]string{program}, args...), os.Environ())
}

// noNetwork refuses to make sockets, but for those between processes and, when asked, for TCP: Landlock says nothing
// of the other kinds, and nothing at all of the network before Linux 6.7.
func noNetwork(tcp bool) error {
	const (
		load, equal, above, and, answer = 0x20, 0x15, 0x35, 0x54, 0x06

		x8664         = 0xc000003e
		socket, uring = 41, 425
		fine, kill    = 0x7fff0000, 0x80000000
		refused       = 0x00050000 | uint32(syscall.EAFNOSUPPORT)
	)
	type step struct {
		code     uint16
		yes, no  uint8
		argument uint32
	}
	others := step{answer, 0, 0, refused}

	if tcp {
		others = step{equal, 1, 0, syscall.AF_INET}
	}
	filter := []step{
		{load, 0, 0, 4}, // the kind of processor: other kinds number their calls otherwise
		{equal, 1, 0, x8664},
		{answer, 0, 0, kill},
		{load, 0, 0, 0}, // the call
		{above, 0, 1, 0x40000000},
		{answer, 0, 0, kill},
		{equal, 3, 0, socket},
		{equal, 0, 1, uring}, // it could make sockets unseen
		{answer, 0, 0, refused},
		{answer, 0, 0, fine},
		{load, 0, 0, 16}, // the family
		{equal, 0, 1, syscall.AF_UNIX},
		{answer, 0, 0, fine},
		others,
		{equal, 0, 4, syscall.AF_INET6},
		{load, 0, 0, 24}, // the type, without its flags
		{and, 0, 0, 0xf},
		{equal, 0, 1, syscall.SOCK_STREAM},
		{answer, 0, 0, fine},
		{answer, 0, 0, refused},
	}
	program := struct {
		length uint16
		first  *step
	}{uint16(len(filter)), &filter[0]}

	if _, _, code := syscall.Syscall(syscall.SYS_PRCTL, setFilter, 2, uintptr(unsafe.Pointer(&program))); code != 0 {
		return fmt.Errorf("seccomp: %w", code)
	}

	return nil
}

// tail keeps the end of what a program says, which could go on for ever.
type tail struct{ kept []byte }

func (t *tail) Write(p []byte) (int, error) {
	const most = 64 << 10

	if t.kept = append(t.kept, p...); len(t.kept) > 2*most {
		t.kept = append([]byte(nil), t.kept[len(t.kept)-most:]...)
	}

	return len(p), nil
}

func (t *tail) String() string { return string(t.kept) }

func confinedCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: confined <program> [argument...]")
	}

	return fmt.Errorf("%s: %w", strconv.Quote(args[0]), becomeConfined(args[0], args[1:]))
}
