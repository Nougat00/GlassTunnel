package main

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"glasstunnel/profile"
)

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
	// There may be memory to give back.
	slack bool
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
	started, first := c.start(want)
	ended := c.release(want)
	changed := started || len(ended) > 0
	if changed {
		c.introduce()
	}
	if e := c.direct(use); e != nil && first == nil {
		first = e
	}
	for _, t := range ended {
		c.slack = true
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

// start brings up the profiles that are not up yet. It says whether any was
// started, and what kept the first of them all from it.
func (c *control) start(want []string) (started bool, first error) {
	for i, id := range want {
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
			if i == 0 {
				first = e
			}
			continue
		}
		delete(c.problem, id)
		c.tunnels = append(c.tunnels, t)
		started = true
	}
	return started, first
}

// release takes the tunnels that are no longer wanted off the list. They are
// closed once nothing is sent to them.
func (c *control) release(want []string) (ended []*tunnel) {
	c.tunnels = slices.DeleteFunc(c.tunnels, func(t *tunnel) bool {
		if slices.Contains(want, t.id) {
			return false
		}
		ended = append(ended, t)
		return true
	})
	return ended
}

// introduce tells the tunnels of each other's addresses, and has the TV ask the
// controller for names while a VPN has DNS servers of its own.
func (c *control) introduce() {
	all, dns := map[netip.Addr]*pipe{}, false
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

// direct sends the TV's traffic and questions for names to the profiles in use.
func (c *control) direct(use []string) error {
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
	// One of those that would take everything is enough.
	c.used = slices.DeleteFunc(order, func(t *tunnel) bool { return t.set.Wide() && t != wide })
	var dns *upstream
	if wide != nil && len(wide.set.DNS) > 0 {
		dns = &upstream{wide.set.DNS, wide.name}
	}
	vpnDNS.Store(dns)
	return c.have.apply(plan(c.used, wide))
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
			p.Always = !p.Wide && !slices.Contains(c.choices.Off, p.ID)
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
		if idOK.MatchString(q.ID) && narrow(q.ID) {
			return c.turn(q.ID, false)
		}
		return c.assign("", "")
	case "add":
		e := add(q.Name, q.Conf, q.Value)
		if e == nil {
			c.again()
		}
		return e
	case "upload":
		return c.openPage()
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
		if narrow(q.ID) {
			return c.turn(q.ID, true)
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
		return c.limit(q.ID, q.Value)
	}
	return c.remove(q.ID)
}

// limit sets the networks a profile is for, also while it is up.
func (c *control) limit(id, networks string) error {
	if e := setNetworks(profiles+"/"+id, networks); e != nil {
		return e
	}
	if c.get(id) != nil {
		c.without(id)
	}
	delete(c.problem, id)
	c.again()
	return c.problem[id]
}

// remove deletes a profile, and takes it out of the choices.
func (c *control) remove(id string) error {
	file := profiles + "/" + id
	if e := os.Remove(file + ".conf"); e != nil {
		return e
	}
	os.Remove(file + ".name")
	os.Remove(file + ".networks")
	delete(c.problem, id)
	if e := c.forget(id); e != nil {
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

// openPage opens a page that takes files once, for ten minutes, in place of the
// one before it.
func (c *control) openPage() error {
	c.closePage()
	keep := func(name, conf, networks string) error {
		e := add(name, conf, networks)
		if e == nil {
			c.Lock()
			defer c.Unlock()
			c.again()
		}
		return e
	}
	p, e := openUpload(keep, func(key string) {
		c.Lock()
		defer c.Unlock()
		c.taken = key
		c.closePage()
	})
	if e != nil {
		return e
	}
	c.page = p
	time.AfterFunc(10*time.Minute, func() {
		c.Lock()
		defer c.Unlock()
		if c.page == p {
			c.closePage()
		}
	})
	return nil
}
func (c *control) closePage() {
	if c.page != nil {
		// From the page's own request, which has to end first.
		go c.page.close()
		c.page = nil
	}
}
