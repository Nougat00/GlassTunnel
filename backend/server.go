package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/vishvananda/netlink"
)

// One controller runs while any tunnel is up, and holds them all, so changing
// which VPN is used is only a change of routes. Programs talk to it over this
// socket: a request on a line, as JSON, and the answer on a line. The command
// line does the same, starting the controller when it is not running.
const socket = run + "/control"

type request struct {
	Do    string `json:"do"`
	ID    string `json:"id"`
	Value string `json:"value"`
	// add
	Name string `json:"name"`
	Conf string `json:"conf"`
	// assign and prepare; the profile for assign is ID.
	App string `json:"app"`
	// prepare: how many milliseconds to give the profile's server to answer.
	Wait int `json:"wait"`
	// The language errors are wanted in, for a program without translations.
	Lang string `json:"lang"`
}

// serve is the controller. It ends by itself a while after it has nothing to do.
func serve() error {
	for _, p := range []string{profiles, run} {
		if e := os.MkdirAll(p, 0700); e != nil {
			return e
		}
	}
	lock, e := os.OpenFile(run+"/lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		// Another was started at the same moment.
		return nil
	}
	if e = migrate(); e != nil {
		return e
	}
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(96 << 20)
	sweep()
	c := &control{have: routes{}, problem: map[string]error{}, last: time.Now(), device: physical(), wall: make(chan []*tunnel, 1)}
	os.Remove(socket)
	l, e := net.Listen("unix", socket)
	if e != nil {
		return e
	}
	go func() {
		for t := range c.wall {
			firewall(t)
		}
	}()
	c.choices = readChoices()
	// The boot script goes with an uninstalled app, the choices stay.
	if c.wanted() {
		c.keep()
	}
	c.Lock()
	c.follow()
	c.want()
	c.Unlock()
	go c.watch()
	end := make(chan os.Signal, 1)
	signal.Notify(end, syscall.SIGTERM, syscall.SIGINT)
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	go c.tend(end)
	go func() {
		for {
			conn, e := l.Accept()
			if e != nil {
				return
			}
			go c.talk(conn)
		}
	}()
	<-end
	c.Lock()
	l.Close()
	again := c.wanted()
	if c.deaf != nil {
		c.deaf()
	}
	c.apps = need{}
	c.settle()
	sweep()
	// After an update of the app, its new controller goes on.
	if file := programFile(); again && c.updated && file != "" {
		lock.Close()
		return spawn(file, "run")
	}
	return nil
}

func (c *control) talk(conn net.Conn) {
	defer conn.Close()
	in := bufio.NewReaderSize(conn, 64<<10)
	for {
		line, e := in.ReadBytes('\n')
		if e != nil {
			return
		}
		var q request
		var r result
		if e = json.Unmarshal(line, &q); e == nil {
			r, e = c.handle(q)
		}
		if json.NewEncoder(conn).Encode(answer(r, e, speak(q.Lang))) != nil {
			return
		}
	}
}

// watch follows the TV from one network to another, as from Wi-Fi to a cable.
func (c *control) watch() {
	changes := make(chan netlink.RouteUpdate, 64)
	if netlink.RouteSubscribe(changes, nil) != nil {
		return
	}
	for range changes {
		time.Sleep(300 * time.Millisecond)
		for len(changes) > 0 {
			<-changes
		}
		now := physical()
		c.Lock()
		if now != c.device {
			c.device = now
			for _, t := range c.tunnels {
				t.bind.use(now)
				if now != "" {
					t.greet()
				}
			}
		}
		c.Unlock()
	}
}

// tend looks a server up again when it has stopped answering, gives back memory
// that a download took, and ends a controller with nothing to do.
func (c *control) tend(end chan os.Signal) {
	missing, moved := 0, int64(0)
	for range time.Tick(15 * time.Second) {
		c.Lock()
		use := c.using()
		var silent []*tunnel
		for _, t := range c.tunnels {
			if slices.Contains(use, t.id) && time.Since(t.seen()) > 150*time.Second {
				silent = append(silent, t)
			}
		}
		// One that could not start, as before the TV had its network, is tried again.
		for _, id := range append(use, c.apps.Ready...) {
			if c.get(id) == nil {
				c.settle()
				break
			}
		}
		was := moved
		moved = 0
		for _, t := range c.tunnels {
			_, down, up := t.numbers()
			moved += down + up
		}
		// Left to itself, Go keeps the engine's buffers for many minutes: some
		// 60 MB, of which a TV has too few. Not while a video plays, which wants
		// them again at once.
		quiet := moved-was < 1<<20
		give := quiet && c.slack
		c.slack = !quiet
		idle := c.page == nil && time.Since(c.last) > time.Minute
		// The app was updated, or removed: then it is gone for more than a moment.
		c.updated = strings.HasSuffix(linked("/proc/self/exe"), " (deleted)")
		if programFile() == "" {
			missing++
		} else {
			missing = 0
		}
		// A new version takes over between two uses. A profile for some networks
		// is always in use: with that one, when nothing much goes through it.
		free := len(c.used) == 0 || quiet && c.apps.Front == "" && c.apps.Rest == ""
		if missing > 2 || idle && (c.updated && free || len(c.tunnels) == 0 && !c.wanted()) {
			select {
			case end <- syscall.SIGTERM:
			default:
			}
		}
		c.Unlock()
		if give {
			// Twice, as the engine's pools let go of a buffer only then.
			runtime.GC()
			debug.FreeOSMemory()
		}
		for _, t := range silent {
			t.again()
		}
	}
}

// ask sends a request to the controller, starting it first where needed.
func ask(q request) (result, error) {
	var last error
	// Twice, as an idle controller may be ending just now.
	for try := 0; try < 2; try++ {
		conn, e := reach()
		if e != nil {
			return nil, failed(e.Error())
		}
		conn.SetDeadline(time.Now().Add(35 * time.Second))
		r := result{}
		if last = json.NewEncoder(conn).Encode(q); last == nil {
			last = json.NewDecoder(conn).Decode(&r)
		}
		conn.Close()
		if last == nil {
			return r, nil
		}
	}
	return nil, last
}
func reach() (net.Conn, error) {
	conn, e := net.Dial("unix", socket)
	if e == nil {
		return conn, nil
	}
	self, e := os.Executable()
	if e != nil {
		return nil, e
	}
	for i := 0; i < 250; i++ {
		// Again now and then: one that was ending may have held the lock.
		if i%50 == 0 {
			if e = spawn(self, "run"); e != nil {
				return nil, e
			}
		}
		time.Sleep(20 * time.Millisecond)
		if conn, e = net.Dial("unix", socket); e == nil {
			return conn, nil
		}
	}
	return nil, e
}
