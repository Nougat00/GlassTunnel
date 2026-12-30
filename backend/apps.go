package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"glasstunnel/profile"
)

// Which profile each app uses, and following the app in front.
//
// Every profile an app uses is kept ready while the TV is on, which sends
// nothing, so an app coming to the front is only a change of routes. On the way
// through a Home screen the last app's stays for a while, so going back to it
// breaks nothing off. Another app's own takes over at once.
//
// A profile for only some networks needs no app: see always.

const appsFile = state + "/apps.json"
const lunaSend = "/usr/bin/luna-send"

// after is how long an app that was left keeps its VPN.
const after = 5 * time.Minute

// Homebrew Channel runs what is in here when the TV starts.
const bootDir = "/var/lib/webosbrew/init.d"
const bootFile = bootDir + "/70-glasstunnel"
const bootScript = `#!/bin/sh
# GlassTunnel VPN: the VPNs in use. Here only while there are any.
R=/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime/glasstunnel
if [ -x "$R" ]; then "$R" status >/dev/null 2>&1 & else rm -f "$0"; fi
`

var appOK = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$")

// choices is what the owner chose, kept in appsFile.
type choices struct {
	// App to profile.
	Apps map[string]string `json:"apps"`
	// The profile for everything else, connected in GlassTunnel or in Glasshouse.
	Rest string `json:"rest"`
	// Profiles for some networks that were disconnected by hand.
	Off []string `json:"off,omitempty"`
}

func readChoices() choices {
	c, good := choices{}, map[string]string{}
	json.Unmarshal([]byte(read(appsFile)), &c)
	for app, id := range c.Apps {
		if appOK.MatchString(app) && idOK.MatchString(id) {
			good[app] = id
		}
	}
	c.Apps = good
	if !idOK.MatchString(c.Rest) {
		c.Rest = ""
	}
	c.Off = slices.DeleteFunc(c.Off, func(id string) bool { return !idOK.MatchString(id) })
	return c
}

// always is the profiles for only some networks. They are used all the time,
// whichever app is in front: each has addresses of its own, so any number of
// them work at once, and an app may have a server behind every one.
func (c *control) always() (ids []string) {
	ps, _ := list()
	for _, p := range ps {
		if !slices.Contains(c.choices.Off, p.ID) && narrow(p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// wanted says whether there is anything to run for.
func (c *control) wanted() bool {
	return c.choices.Rest != "" || len(c.choices.Apps) > 0 || len(c.always()) > 0
}

// again follows a change of the profiles themselves.
func (c *control) again() error {
	if e := c.keep(); e != nil {
		return e
	}
	c.follow()
	return c.want()
}

// turn connects or disconnects a profile for some networks.
func (c *control) turn(id string, on bool) error {
	before := c.choices
	c.choices.Off = slices.DeleteFunc(slices.Clone(before.Off), func(x string) bool { return x == id })
	if !on {
		c.choices.Off = append(c.choices.Off, id)
		if before.Rest == id {
			c.choices.Rest = ""
		}
	}
	if e := c.keep(); e != nil {
		c.choices = before
		return e
	}
	c.follow()
	c.want()
	if on {
		return c.problem[id]
	}
	return nil
}

// keep writes the choices down, and has the TV start GlassTunnel with itself
// for as long as there are any.
func (c *control) keep() error {
	data, _ := json.Marshal(c.choices)
	if e := save(appsFile, data); e != nil {
		return e
	}
	if !c.wanted() {
		os.Remove(bootFile)
	} else if _, e := os.Stat(bootDir); e == nil && read(bootFile) != strings.TrimSpace(bootScript) {
		if e = save(bootFile, []byte(bootScript)); e != nil {
			return e
		}
		return os.Chmod(bootFile, 0755)
	}
	return nil
}

// between is a screen that comes between two apps: the TV's Home, GlassTunnel
// itself, and Glasshouse's screens other than its player and its add-ons.
func between(app string) bool {
	return app == "" || app == "com.webos.app.home" || app == appID ||
		strings.HasPrefix(app, "com.tvweb.") && app != "com.tvweb.iptv" && !strings.HasPrefix(app, "com.tvweb.addon.")
}

// front is the app in front, also while something between apps is.
type front struct {
	app string
	// When it stops counting; zero for not yet.
	until time.Time
	// Profiles of apps that were left, and until when they are still used.
	left map[string]time.Time
	next *time.Timer
}

func (f *front) over() bool { return !f.until.IsZero() && !time.Now().Before(f.until) }

// want works out from the choices, the app in front and the TV's power what the
// tunnels should be, and brings them there.
func (c *control) want() error {
	c.apps = need{}
	if c.asleep {
		c.front.left = nil
		return c.settle()
	}
	c.apps.Rest = c.choices.Rest
	for _, id := range c.choices.Apps {
		if !slices.Contains(c.apps.Ready, id) {
			c.apps.Ready = append(c.apps.Ready, id)
		}
	}
	slices.Sort(c.apps.Ready)
	next := c.front.until
	if !c.front.over() {
		c.apps.Front = c.choices.Apps[c.front.app]
	} else {
		next = time.Time{}
	}
	for id, until := range c.front.left {
		if !time.Now().Before(until) || !slices.Contains(c.apps.Ready, id) {
			delete(c.front.left, id)
			continue
		}
		c.apps.Use = append(c.apps.Use, id)
		if next.IsZero() || until.Before(next) {
			next = until
		}
	}
	slices.Sort(c.apps.Use)
	c.apps.Use = append(c.apps.Use, c.always()...)
	if c.front.next != nil {
		c.front.next.Stop()
	}
	if !next.IsZero() {
		c.front.next = time.AfterFunc(time.Until(next)+time.Millisecond, func() {
			c.Lock()
			defer c.Unlock()
			c.want()
		})
	}
	return c.settle()
}

// opened is told of each app that comes to the front.
func (c *control) opened(app string) error {
	f := &c.front
	if c.choices.Apps[app] == "" && between(app) {
		if f.until.IsZero() {
			f.until = time.Now().Add(after)
		}
		return c.want()
	}
	was, now := "", c.choices.Apps[app]
	if !f.over() {
		was = c.choices.Apps[f.app]
	}
	f.app, f.until = app, time.Time{}
	delete(f.left, now)
	if was != "" && was != now {
		if f.left == nil {
			f.left = map[string]time.Time{}
		}
		f.left[was] = time.Now().Add(after)
	}
	return c.want()
}

// prepare is for a launcher about to open an app: its VPN is put to use now.
// Should the app never come to the front, that ends as for one that was left.
func (c *control) prepare(app string) error {
	if c.choices.Apps[app] == "" || c.asleep {
		return nil
	}
	c.opened(app)
	c.front.until = time.Now().Add(after)
	return c.want()
}

// assign sets the profile an app uses, or that of everything else where no app
// is named. No profile is none.
func (c *control) assign(app, id string) error {
	if app != "" && !appOK.MatchString(app) || id != "" && !idOK.MatchString(id) {
		return profile.Fail{Key: notFound}
	}
	if id != "" {
		if _, e := os.Stat(profiles + "/" + id + ".conf"); e != nil {
			return profile.Fail{Key: notFound}
		}
	}
	old, rest := c.choices.Apps[app], c.choices.Rest
	c.set(app, id)
	if e := c.keep(); e != nil {
		c.set(app, old)
		c.choices.Rest = rest
		return e
	}
	c.follow()
	return c.want()
}
func (c *control) set(app, id string) {
	switch {
	case app == "":
		c.choices.Rest = id
	case id == "":
		delete(c.choices.Apps, app)
	default:
		c.choices.Apps[app] = id
	}
}

// forget takes a profile that is deleted out of the choices.
func (c *control) forget(id string) error {
	for app, x := range c.choices.Apps {
		if x == id {
			delete(c.choices.Apps, app)
		}
	}
	if c.choices.Rest == id {
		c.choices.Rest = ""
	}
	c.choices.Off = slices.DeleteFunc(c.choices.Off, func(x string) bool { return x == id })
	e := c.keep()
	c.follow()
	return e
}

// off is the power states in which the TV is not in use. "Screen Off" is not
// one: music may be playing.
var off = []string{"alwaysready", "activestandby", "standby", "suspend", "preparesuspend", "requestpoweroff", "poweroff", "off"}

// follow listens to the TV while there is something to run for.
func (c *control) follow() {
	if !c.wanted() {
		if c.deaf != nil {
			c.deaf()
			c.deaf = nil
		}
		c.front, c.asleep = front{}, false
		return
	}
	if c.deaf != nil {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	c.deaf = stop
	go listen(ctx, "com.webos.applicationManager/getForegroundAppInfo", func(line []byte) {
		var m struct {
			AppID *string `json:"appId"`
		}
		if json.Unmarshal(line, &m) == nil && m.AppID != nil {
			c.heard(ctx, func() { c.opened(*m.AppID) })
		}
	})
	go listen(ctx, "com.webos.service.tvpower/power/getPowerState", func(line []byte) {
		var m struct {
			State string `json:"state"`
		}
		if json.Unmarshal(line, &m) != nil || m.State == "" {
			return
		}
		name := strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(m.State))
		c.heard(ctx, func() {
			if asleep := slices.Contains(off, name); asleep != c.asleep {
				c.asleep = asleep
				c.want()
			}
		})
	})
}
func (c *control) heard(ctx context.Context, do func()) {
	c.Lock()
	defer c.Unlock()
	if ctx.Err() == nil {
		do()
	}
}

// listen gives each answer of a subscription, and subscribes again when it ends.
func listen(ctx context.Context, uri string, each func([]byte)) {
	for ctx.Err() == nil {
		p := exec.CommandContext(ctx, lunaSend, "-i", "luna://"+uri, `{"subscribe":true}`)
		// Not left behind by a controller that is killed.
		p.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if out, e := p.StdoutPipe(); e == nil && p.Start() == nil {
			lines := bufio.NewScanner(out)
			lines.Buffer(nil, 1<<20)
			for lines.Scan() {
				each(lines.Bytes())
			}
			p.Process.Kill()
			p.Wait()
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}
