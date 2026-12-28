package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"glasstunnel/profile"

	"github.com/vishvananda/netlink"
)

// One controller runs while any tunnel is up, and holds them all, so changing
// which VPN is used is only a change of routes. Programs talk to it over this
// socket: a request on a line, as JSON, and the answer on a line. The command
// line does the same, starting the controller when it is not running.
const socket = run + "/control"

const maxConf = 200 << 10

var badFile = profile.Fail{Key: "Choose a .conf file under 200 KB."}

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

// need is what is needed at the moment: the profiles to have up, those of them
// to use, the one of the app in front, which comes first, and the one for
// everything else.
type need struct {
	Ready, Use  []string
	Front, Rest string
}

type control struct {
	sync.Mutex
	tunnels []*tunnel
	// Those that traffic is sent to, and how.
	used    []*tunnel
	have    routes
	problem map[string]error
	// What was chosen, what the TV is doing, and what follows from the two.
	choices choices
	front   front
	asleep  bool
	apps    need
	// Stops following the TV; nil while it is not followed.
	deaf  func()
	stop  func()
	page  *page
	taken string
	last  time.Time
	// The program was replaced while it ran.
	updated bool
	// The TV's own network interface, and whether the firewall is behind.
	device string
	wall   chan []*tunnel
}

func (c *control) get(id string) *tunnel {
	for _, t := range c.tunnels {
		if t.id == id {
			return t
		}
	}
	return nil
}

// using is the profiles to send traffic to, the most wanted first.
func (c *control) using() []string {
	ids := []string{}
	for _, id := range append([]string{c.apps.Front, c.apps.Rest}, c.apps.Use...) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// settle brings the tunnels, routes and DNS to what is asked for. It returns
// what kept the first profile from starting.
func (c *control) settle() error {
	use := c.using()
	want := append(slices.Clone(use), c.apps.Ready...)
	changed := false
	var first error
	for _, id := range want {
		if c.get(id) != nil {
			continue
		}
		numbers, taken := map[int]bool{}, map[string]bool{}
		for _, t := range c.tunnels {
			numbers[t.n] = true
			for _, p := range t.pipe.pairs {
				taken[p.here.String()] = true
			}
		}
		t, e := up(id, c.device, numbers, taken)
		if e != nil {
			c.problem[id] = e
			if id == want[0] {
				first = e
			}
			continue
		}
		delete(c.problem, id)
		c.tunnels = append(c.tunnels, t)
		changed = true
	}
	drop := []*tunnel{}
	keep := []*tunnel{}
	for _, t := range c.tunnels {
		if slices.Contains(want, t.id) {
			keep = append(keep, t)
		} else {
			drop = append(drop, t)
		}
	}
	c.tunnels = keep
	changed = changed || len(drop) > 0
	if changed {
		all := map[netip.Addr]*pipe{}
		dns := false
		for _, t := range c.tunnels {
			for _, p := range t.pipe.pairs {
				all[p.here] = t.pipe
			}
			dns = dns || t.set.Wide() && len(t.set.DNS) > 0
		}
		owners.Store(&all)
		if dns && c.stop == nil {
			readDNS()
			stop, e := pointDNS()
			if e != nil {
				fmt.Fprintln(os.Stderr, "DNS:", e)
			}
			c.stop = stop
		}
		if !dns && c.stop != nil {
			c.stop()
			c.stop = nil
		}
	}

	var wide *tunnel
	order := []*tunnel{}
	for i, id := range use {
		t := c.get(id)
		if t == nil {
			continue
		}
		order = append(order, t)
		// What an app that was left needs may stay in use beside another's, but
		// not take the TV's other traffic.
		if wide == nil && t.set.Wide() && (id == c.apps.Front || id == c.apps.Rest) {
			wide = t
		}
		if i == 0 || t == wide {
			t.greet()
		}
	}
	c.used = slices.DeleteFunc(slices.Clone(order), func(t *tunnel) bool { return t.set.Wide() && t != wide })
	var dns *upstream
	if wide != nil && len(wide.set.DNS) > 0 {
		dns = &upstream{wide.set.DNS, wide.name}
	}
	vpnDNS.Store(dns)
	if e := c.have.apply(plan(order, wide)); e != nil && first == nil {
		first = e
	}
	for _, t := range drop {
		t.close()
	}
	if changed {
		// Beside the work: it takes longer than all the rest, and no app waits for it.
		select {
		case <-c.wall:
		default:
		}
		c.wall <- slices.Clone(c.tunnels)
	}
	return first
}

func (c *control) status(say voice) (result, error) {
	ps, e := list()
	if e != nil {
		return nil, e
	}
	active, answered := "", false
	for i := range ps {
		p := &ps[i]
		if set, e := load(p.ID); e != nil {
			// Its networks may be the TV's own by now, or Koster took a file
			// that is no profile.
			p.Problem = say.why(e)
		} else {
			p.Wide = set.Wide()
		}
		if e := c.problem[p.ID]; e != nil {
			p.Problem = say.why(e)
		}
		t := c.get(p.ID)
		if t == nil {
			continue
		}
		p.Used = slices.Contains(c.used, t)
		last, down, up := t.numbers()
		p.Down, p.Up = down, up
		switch {
		case last.IsZero():
			p.State = "waiting"
		case !p.Used:
			p.State = "ready"
		case time.Since(last) > 200*time.Second && t.asking():
			p.State = "waiting"
		default:
			p.State = "connected"
		}
		if t.lost.Load() && last.IsZero() {
			p.Problem = say.T(refused)
		}
		if p.ID == c.choices.Rest {
			active, answered = p.ID, p.State == "connected"
		}
	}
	return result{"profiles": ps, "active": active, "answered": answered, "apps": c.choices.Apps, "uploaded": c.taken}, nil
}

func (c *control) handle(q request) (result, error) {
	c.Lock()
	c.last = time.Now()
	e := c.change(q)
	if id := c.choices.Apps[q.App]; q.Do == "prepare" && id != "" {
		// Not holding up other requests, such as for another app.
		until := time.Now().Add(time.Duration(min(q.Wait, 10000)) * time.Millisecond)
		for t := c.get(id); t != nil && c.get(id) == t && time.Since(t.seen()) > 3*time.Minute && time.Now().Before(until); {
			c.Unlock()
			time.Sleep(10 * time.Millisecond)
			c.Lock()
		}
	}
	defer c.Unlock()
	r, se := c.status(speak(q.Lang))
	if se != nil {
		return nil, se
	}
	if q.Do == "upload" && e == nil {
		r["url"], r["session"] = c.page.url, c.page.key
	}
	return r, e
}

func (c *control) change(q request) error {
	switch q.Do {
	case "status":
		return nil
	case "assign":
		return c.assign(q.App, q.ID)
	case "prepare":
		return c.prepare(q.App)
	case "disconnect":
		return c.assign("", "")
	case "add":
		return add(q.Name, q.Conf, q.Value)
	case "upload":
		c.closePage()
		p, e := openUpload(add, func(key string) {
			c.Lock()
			defer c.Unlock()
			c.taken = key
			c.closePage()
		})
		c.page = p
		if e == nil {
			time.AfterFunc(10*time.Minute, func() {
				c.Lock()
				defer c.Unlock()
				if c.page == p {
					c.closePage()
				}
			})
		}
		return e
	case "close-upload":
		if c.page != nil && c.page.key == q.ID {
			c.closePage()
		}
		return nil
	case "connect", "delete", "networks", "rename":
	default:
		return errors.New("Unknown action.")
	}
	if !idOK.MatchString(q.ID) {
		return profile.Fail{Key: notFound}
	}
	file := profiles + "/" + q.ID
	if _, e := os.Stat(file + ".conf"); e != nil {
		return profile.Fail{Key: notFound}
	}
	switch q.Do {
	case "connect":
		// The one from before stays if this one cannot start.
		if c.get(q.ID) == nil {
			if _, e := load(q.ID); e != nil {
				return e
			}
		}
		before := c.choices.Rest
		e := c.assign("", q.ID)
		if e != nil && c.get(q.ID) == nil {
			c.assign("", before)
		}
		return e
	case "rename":
		name := title(q.Value)
		if name == "" {
			return nil
		}
		return save(file+".name", []byte(name))
	case "networks":
		if e := setNetworks(file, q.Value); e != nil {
			return e
		}
		if c.get(q.ID) != nil {
			c.without(q.ID)
			return c.want()
		}
		delete(c.problem, q.ID)
		return nil
	}
	// delete
	if e := os.Remove(file + ".conf"); e != nil {
		return e
	}
	os.Remove(file + ".name")
	os.Remove(file + ".networks")
	delete(c.problem, q.ID)
	if e := c.forget(q.ID); e != nil {
		return e
	}
	return c.want()
}

// without takes a tunnel down so that want starts it again, as its profile now
// is.
func (c *control) without(id string) {
	other := func(ids []string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
	}
	if c.apps.Front == id {
		c.apps.Front = ""
	}
	if c.apps.Rest == id {
		c.apps.Rest = ""
	}
	c.apps.Use, c.apps.Ready = other(c.apps.Use), other(c.apps.Ready)
	c.settle()
}
func (c *control) closePage() {
	if c.page != nil {
		// From the page's own request, which has to end first.
		go c.page.close()
		c.page = nil
	}
}

// title is a name fit to show: one line, not too long.
func title(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

// add keeps a new profile once it is known to be good.
func add(name, conf, networks string) error {
	if len(conf) == 0 || len(conf) > maxConf {
		return badFile
	}
	p, e := profile.Parse(conf)
	if e != nil {
		return e
	}
	only, e := profile.Networks(networks)
	if e == nil {
		e = p.Limit(only, localNetworks())
	}
	if e != nil {
		return e
	}
	if name = title(name); name == "" {
		name = "VPN"
	}
	file := profiles + "/" + token(8)
	if e = save(file+".name", []byte(name)); e == nil && len(only) > 0 {
		e = save(file+".networks", []byte(strings.Join(only, " ")))
	}
	// Last, as a profile is listed by its .conf.
	if e == nil {
		e = save(file+".conf", []byte(conf))
	}
	return e
}

// setNetworks keeps the networks a profile is limited to; none lifts the limit.
func setNetworks(file, text string) error {
	networks, e := profile.Networks(text)
	if e != nil {
		return e
	}
	raw, e := os.ReadFile(file + ".conf")
	if e != nil {
		return e
	}
	p, e := profile.Parse(string(raw))
	if e != nil {
		return e
	}
	if e = p.Limit(networks, localNetworks()); e != nil {
		return e
	}
	if len(networks) == 0 {
		if e = os.Remove(file + ".networks"); os.IsNotExist(e) {
			e = nil
		}
		return e
	}
	return save(file+".networks", []byte(strings.Join(networks, " ")))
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
	if c.choices.any() {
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
	again := c.choices.any()
	c.choices = choices{}
	c.follow()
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

// tend looks a server up again when it has stopped answering, and ends a
// controller with nothing to do.
func (c *control) tend(end chan os.Signal) {
	missing := 0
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
		idle := c.page == nil && time.Since(c.last) > time.Minute
		// The app was updated, or removed: then it is gone for more than a moment.
		c.updated = strings.HasSuffix(linked("/proc/self/exe"), " (deleted)")
		if programFile() == "" {
			missing++
		} else {
			missing = 0
		}
		if missing > 2 || idle && (!c.choices.any() && len(c.tunnels) == 0 || c.updated && len(c.used) == 0) {
			select {
			case end <- syscall.SIGTERM:
			default:
			}
		}
		c.Unlock()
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
