package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"glasstunnel/profile"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const appID = "io.github.nougat00.glasstunnel"
const state = "/var/lib/webosbrew/glasstunnel"
const profiles = state + "/profiles"
const run = "/var/run/glasstunnel"

// Koster, which GlassTunnel grew out of, keeps its profiles here.
const koster = "/var/lib/webosbrew/koster/profiles"

// The messages of the controller itself; those about a profile are in profile/.
const (
	noRoot     = "Turn on root access in Homebrew Channel, then open GlassTunnel again."
	notFound   = "Profile not found."
	noTun      = "This TV's software has no TUN device, which a VPN needs."
	notStarted = "The VPN could not start."
	refused    = "The VPN server's address or the profile's keys were not accepted. Check the profile and the TV's internet connection."
	noNetwork  = "Connect the TV to your network and try again."
)

// failed is for what the owner cannot put right: they are told it did not
// start, and the reason goes to stderr.
func failed(why string) error {
	fmt.Fprintln(os.Stderr, "start:", why)
	return profile.Fail{Key: notStarted}
}

type entry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Networks []string `json:"networks"`
	// off, ready, waiting for the server, or connected.
	State string `json:"state"`
	// Used is whether traffic is sent to it.
	Used bool `json:"used"`
	// Wide is whether it takes the TV's other traffic too, not only its networks.
	Wide bool  `json:"wide"`
	Down int64 `json:"down"`
	Up   int64 `json:"up"`
	// Problem is why it is not up, as error and key are.
	Problem string `json:"problem,omitempty"`
}
type result map[string]interface{}

var idOK = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")

func token(n int) string {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func save(file string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(file), ".new-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), file)
}
func linked(file string) string { s, _ := os.Readlink(file); return s }

// programFile is this program's file, or none once it was removed.
func programFile() string {
	file := strings.TrimSuffix(linked("/proc/self/exe"), " (deleted)")
	if _, e := os.Stat(file); e != nil {
		return ""
	}
	return file
}
func read(file string) string { b, _ := os.ReadFile(file); return strings.TrimSpace(string(b)) }
func list() ([]entry, error) {
	entries, e := os.ReadDir(profiles)
	if e != nil {
		return nil, e
	}
	ps := []entry{}
	for _, f := range entries {
		id := strings.TrimSuffix(f.Name(), ".conf")
		if id == f.Name() || !idOK.MatchString(id) {
			continue
		}
		name := read(profiles + "/" + id + ".name")
		if name == "" {
			name = id
		}
		networks, _ := profile.Networks(read(profiles + "/" + id + ".networks"))
		ps = append(ps, entry{ID: id, Name: name, Networks: networks, State: "off"})
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Name != ps[j].Name {
			return ps[i].Name < ps[j].Name
		}
		return ps[i].ID < ps[j].ID
	})
	return ps, nil
}

// migrate copies Koster's profiles once, leaving Koster's own as they are.
func migrate() error {
	if read(state+"/migration") != "" {
		return nil
	}
	files, e := os.ReadDir(koster)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	for _, f := range files {
		id := strings.TrimSuffix(f.Name(), ".conf")
		if id == f.Name() || !idOK.MatchString(id) {
			continue
		}
		data, e := os.ReadFile(koster + "/" + id + ".conf")
		if e != nil {
			return e
		}
		if e = save(profiles+"/"+id+".name", []byte(read(koster+"/"+id+".name"))); e != nil {
			return e
		}
		if e = save(profiles+"/"+id+".conf", data); e != nil {
			return e
		}
	}
	return save(state+"/migration", []byte("1"))
}

// cmd runs a program, which is given up on after a while: a name that does not
// resolve would otherwise hold the lock, and Disconnect with it.
func cmd(program string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, program, args...)
	if e := c.Run(); e != nil {
		return fmt.Errorf("%s failed (%s)", filepath.Base(program), e)
	}
	return nil
}
func spawn(program string, args ...string) error {
	c := exec.Command(program, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e := c.Start(); e != nil {
		return e
	}
	return c.Process.Release()
}

// native goes on as the 64-bit program where the TV can run it. Many TVs run
// their apps' services in 32 bits on a 64-bit processor, for which Go has no
// fast encryption in 32 bits.
func native() {
	var u unix.Utsname
	if runtime.GOARCH != "arm" || unix.Uname(&u) != nil || unix.ByteSliceToString(u.Machine[:]) != "aarch64" {
		return
	}
	if self, e := os.Executable(); e == nil {
		// Comes back only if it cannot be run.
		syscall.Exec(filepath.Join(filepath.Dir(self), "arm64", filepath.Base(self)), os.Args, os.Environ())
	}
}

// ownFiles closes what whoever started this left open. The Luna service's
// connection to the TV's bus is one: while the controller holds it, the bus takes
// a service that has closed for a running one, and requests to it wait for ever.
func ownFiles() {
	files, _ := os.ReadDir("/proc/self/fd")
	for _, f := range files {
		n, e := strconv.Atoi(f.Name())
		if e != nil || n < 3 {
			continue
		}
		// Go's own all have this flag.
		if flags, e := unix.FcntlInt(uintptr(n), unix.F_GETFD, 0); e == nil && flags&unix.FD_CLOEXEC == 0 {
			unix.Close(n)
		}
	}
}
func main() {
	ownFiles()
	native()
	syscall.Umask(0077)
	arg := func(i int) string {
		if len(os.Args) > i {
			return os.Args[i]
		}
		return ""
	}
	r, e := result{}, error(nil)
	q := request{Do: arg(1), ID: arg(2), Value: arg(3)}
	switch {
	case os.Geteuid() != 0:
		e = profile.Fail{Key: noRoot}
	case q.Do == "run":
		if e = serve(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	default:
		if q.Do == "" {
			q.Do = "status"
		}
		switch q.Do {
		case "status":
			q.ID, q.Lang = "", arg(2)
		case "assign":
			// assign APP [PROFILE], "" for every other app.
			q.App, q.ID, q.Value = arg(2), arg(3), ""
		case "add":
			// add NAME [NETWORKS], the .conf on stdin: keys have no place in arguments.
			var b []byte
			q.Name, q.ID = q.ID, ""
			b, e = io.ReadAll(io.LimitReader(os.Stdin, maxConf+1))
			q.Conf = string(b)
		}
		if e == nil {
			r, e = ask(q)
		}
	}
	json.NewEncoder(os.Stdout).Encode(answer(r, e, speak(q.Lang)))
}

// answer adds what went wrong to a result.
func answer(r result, e error, say voice) result {
	if r == nil {
		r = result{}
	}
	if e != nil {
		r["error"] = say.why(e)
		// For a reader with translations of its own.
		if f, ok := e.(profile.Fail); ok {
			r["key"], r["arg"] = f.Key, f.Arg
		}
	}
	return r
}
