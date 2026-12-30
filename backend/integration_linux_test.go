//go:build integration

package main

// Runs the built controller in a small internet of its own, on a Linux that
// can be thrown away: see tests/linux.sh. The TV is this process; a router and
// two VPN servers, A and B, are others, each with its own network. Every one
// of them has a web server at the same address, so an answer says which way
// the TV's traffic went.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"glasstunnel/profile"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/vishvananda/netlink"
	"golang.org/x/crypto/curve25519"
)

const (
	program = "/runtime/glasstunnel"
	web     = "198.51.100.1"
	awg     = "Jc = 3\nJmin = 32\nJmax = 72\nS1 = 23\nS2 = 28\nH1 = 112233\nH2 = 223344\nH3 = 334455\nH4 = 445566\n"
)

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func check(e error) {
	if e != nil {
		panic(e)
	}
}

// keys are made from a name, so that both sides know them.
func keys(name string) (private, public string) {
	k := make([]byte, 32)
	copy(k[1:], name)
	p, _ := curve25519.X25519(k, curve25519.Basepoint)
	return base64.StdEncoding.EncodeToString(k), base64.StdEncoding.EncodeToString(p)
}
func addr(link netlink.Link, a string) {
	x, e := netlink.ParseAddr(a)
	check(e)
	check(netlink.AddrAdd(link, x))
}
func link(name string) netlink.Link {
	for {
		if l, e := netlink.LinkByName(name); e == nil {
			check(netlink.LinkSetUp(l))
			return l
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestMain(m *testing.M) {
	if role := os.Getenv("ROLE"); role != "" {
		play(role)
		select {}
	}
	os.Exit(m.Run())
}

// play is the router R or a VPN server.
func play(role string) {
	lo := link("lo")
	addr(lo, web+"/32")
	eth := link("eth" + role)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, role+" "+r.RemoteAddr) })
	mux.HandleFunc("/much", func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<20)
		for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
			if _, e := w.Write(b); e != nil {
				return
			}
		}
	})
	// A connection that stays open, to see what becomes of it.
	l, e := net.Listen("tcp", web+":7")
	check(e)
	go func() {
		for {
			c, _ := l.Accept()
			go io.Copy(c, c)
		}
	}()
	go http.ListenAndServe(web+":80", mux)
	dns := "192.168.41.1:53"
	if role == "R" {
		addr(eth, "192.168.41.1/24")
		os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0)
		for i, s := range []string{"A", "B"} {
			l := link("eth" + s + "R")
			addr(l, fmt.Sprintf("192.168.%d.1/24", 42+i))
			_, to, _ := net.ParseCIDR(fmt.Sprintf("203.0.113.%d/32", i+1))
			for netlink.RouteAdd(&netlink.Route{Dst: to, Gw: net.IPv4(192, 168, byte(42+i), 2)}) != nil {
				time.Sleep(10 * time.Millisecond)
			}
		}
	} else {
		i := int(role[0] - 'A')
		addr(eth, fmt.Sprintf("192.168.%d.2/24", 42+i))
		addr(lo, fmt.Sprintf("203.0.113.%d/32", i+1))
		check(netlink.RouteAdd(&netlink.Route{Gw: net.IPv4(192, 168, byte(42+i), 1)}))
		private, _ := keys(role)
		_, tv := keys("tv" + role)
		extra := ""
		if role == "B" {
			extra = awg
		}
		// The parser wants an address, which the test sets itself.
		p, e := profile.Parse("[Interface]\nPrivateKey = " + private + "\nListenPort = 51820\nAddress = 10.2.0.1\n" + extra + "[Peer]\nPublicKey = " + tv + "\nAllowedIPs = 10.2.0.2/32\n")
		check(e)
		d, e := tun.CreateTUN("wg", 1420)
		check(e)
		dev := device.NewDevice(d, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, role+" "))
		check(dev.IpcSet(p.Device + "public_key=" + p.Peers[0].Key + "\n" + p.Peers[0].Lines))
		w := link("wg")
		addr(w, "10.2.0.1/24")
		addr(w, "192.168.50.1/24")
		check(dev.Up())
		dns = "10.2.0.1:53"
	}
	// Any name is at an address that tells the servers apart.
	u, e := net.ListenPacket("udp", dns)
	check(e)
	for {
		b := make([]byte, 512)
		n, from, e := u.ReadFrom(b)
		if e != nil || n < 12 {
			continue
		}
		q := b[:n]
		end := 12
		for q[end] != 0 {
			end += int(q[end]) + 1
		}
		a := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, q[12:end+5]...)
		if q[end+2] == 1 {
			a[7] = 1
			a = append(a, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 9, 9, 9, role[0])
		}
		u.WriteTo(a, from)
	}
}
func internet(t *testing.T) {
	pids := map[string]int{}
	for _, role := range []string{"R", "A", "B"} {
		c := exec.Command("/proc/self/exe")
		c.Env = append(os.Environ(), "ROLE="+role)
		c.Stderr, c.Stdout = os.Stderr, os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
		must(t, c.Start())
		pids[role] = c.Process.Pid
	}
	wire := func(a, b string, nsA, nsB int) {
		must(t, netlink.LinkAdd(&netlink.Veth{LinkAttrs: netlink.LinkAttrs{Name: a}, PeerName: b}))
		for name, ns := range map[string]int{a: nsA, b: nsB} {
			if ns != 0 {
				l, e := netlink.LinkByName(name)
				must(t, e)
				must(t, netlink.LinkSetNsPid(l, ns))
			}
		}
	}
	link("lo")
	wire("lan0", "ethR", 0, pids["R"])
	wire("ethAR", "ethA", pids["R"], pids["A"])
	wire("ethBR", "ethB", pids["R"], pids["B"])
	addr(link("lan0"), "192.168.41.5/24")
	must(t, netlink.RouteAdd(&netlink.Route{Gw: net.IPv4(192, 168, 41, 1)}))
	must(t, os.WriteFile(resolvConf, []byte("nameserver 192.168.41.1\n"), 0644))
}

func fine(t testing.TB, args ...string) result {
	t.Helper()
	r := run1(t, "", args...)
	if r["error"] != nil {
		t.Fatalf("%v: %v", args, r)
	}
	return r
}
func run1(t testing.TB, stdin string, args ...string) result {
	t.Helper()
	c := exec.Command(program, args...)
	c.Stdin = strings.NewReader(stdin)
	c.Stderr = os.Stderr
	b, e := c.Output()
	must(t, e)
	r := result{}
	must(t, json.Unmarshal(b, &r))
	return r
}

// The TV's own part: a luna-send that says what the test writes in these files.
const (
	frontFile = "/tmp/getForegroundAppInfo"
	powerFile = "/tmp/getPowerState"
)

func standIn(t testing.TB) {
	t.Helper()
	must(t, os.MkdirAll(bootDir, 0755))
	must(t, os.WriteFile(lunaSend, []byte("#!/bin/sh\nexec tail -n 1 -f /tmp/${2##*/}\n"), 0755))
	say(t, powerFile, `{"state": "Active", "returnValue": true}`)
	say(t, frontFile, `{"appId": "", "returnValue": true}`)
}
func say(t testing.TB, file, line string) {
	t.Helper()
	f, e := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	must(t, e)
	_, e = f.WriteString(line + "\n")
	must(t, e)
	must(t, f.Close())
}

// bring opens an app as a launcher does: its VPN first, and then the app. It
// returns how long the VPN took.
func bring(t testing.TB, app string) time.Duration {
	t.Helper()
	at := time.Now()
	r, e := ask(request{Do: "prepare", App: app, Wait: 3000})
	if e != nil || r["error"] != nil {
		t.Fatal(e, r)
	}
	took := time.Since(at)
	show(t, app)
	return took
}

// show has the TV say that an app is in front.
func show(t testing.TB, app string) {
	t.Helper()
	say(t, frontFile, `{"appId": "`+app+`", "returnValue": true}`)
	// The stand-in's tail looks once a second.
	time.Sleep(1200 * time.Millisecond)
}
func stateOf(t testing.TB, id string) string {
	t.Helper()
	for _, p := range fine(t)["profiles"].([]interface{}) {
		if p := p.(map[string]interface{}); p["id"] == id {
			return p["state"].(string)
		}
	}
	return ""
}

// way is who answers on the internet, over new connections.
func way(t testing.TB) string {
	t.Helper()
	c := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	r, e := c.Get("http://" + web + "/")
	if e != nil {
		return e.Error()
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b[:1])
}

// name looks a name up as the TV's programs do, by the first server that
// answers. Go's own resolver would read the file again only every 5 seconds.
func name() string {
	last := "no server"
	for _, l := range strings.Split(read(resolvConf), "\n") {
		var found string
		if found, last = lookAt(strings.TrimPrefix(l, "nameserver ")); found != "" {
			return found
		}
	}
	return last
}
func nameAt(server string) string {
	found, why := lookAt(server)
	return found + why
}

// lookAt asks one server for a name: who answered, or what went wrong.
func lookAt(server string) (found, why string) {
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server+":53")
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	a, e := r.LookupIP(ctx, "ip4", "video.example")
	if e != nil {
		return "", e.Error()
	}
	return string(a[0].To4()[3:]), ""
}
func expect(t testing.TB, what, want string) {
	t.Helper()
	if w, n := way(t), name(); w != want || n != want {
		t.Fatalf("%s: web by %s, names by %s, not %s", what, w, n, want)
	}
}
func echo(c net.Conn) error {
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, e := c.Write([]byte("x")); e != nil {
		return e
	}
	_, e := io.ReadFull(c, make([]byte, 1))
	return e
}
func open(t testing.TB) net.Conn {
	t.Helper()
	c, e := net.DialTimeout("tcp", web+":7", 4*time.Second)
	must(t, e)
	must(t, echo(c))
	return c
}
func conf(role, ips string) string {
	private, _ := keys("tv" + role)
	_, public := keys(role)
	extra := ""
	if role == "B" {
		extra = awg
	}
	return "[Interface]\nPrivateKey = " + private + "\nAddress = 10.2.0.2/32\nDNS = 10.2.0.1\n" + extra +
		"[Peer]\nPublicKey = " + public + "\nAllowedIPs = " + ips + "\nEndpoint = 203.0.113." + map[string]string{"A": "1", "B": "2"}[role] + ":51820\n"
}

func TestController(t *testing.T) {
	internet(t)
	standIn(t)
	before := read(resolvConf)
	must(t, os.MkdirAll(koster, 0700))
	// Koster's own profile, copied at the first run and left in place.
	must(t, os.WriteFile(koster+"/A.conf", []byte(conf("A", "0.0.0.0/0")), 0600))
	must(t, os.WriteFile(koster+"/A.name", []byte("Home"), 0600))
	if l := fine(t)["profiles"].([]interface{}); len(l) != 1 || l[0].(map[string]interface{})["name"] != "Home" {
		t.Fatal(l)
	}
	if _, e := os.Stat(koster + "/A.conf"); e != nil {
		t.Fatal("Koster's profile is gone")
	}
	// From here on B has the same address as A, as some providers give out.
	must(t, os.WriteFile(profiles+"/B.conf", []byte(conf("B", "0.0.0.0/0")), 0600))
	must(t, os.WriteFile(profiles+"/L.conf", []byte(conf("A", "0.0.0.0/0")), 0600))
	expect(t, "no VPN", "R")

	// Ready is not used.
	fine(t, "assign", "app.a", "A")
	fine(t, "assign", "app.b", "B")
	if read(bootFile) != strings.TrimSpace(bootScript) {
		t.Fatal("not started with the TV")
	}
	expect(t, "ready", "R")
	for _, id := range []string{"A", "B"} {
		for until := time.Now().Add(3 * time.Second); stateOf(t, id) != "ready"; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatal(id, " is ", stateOf(t, id))
			}
		}
	}
	plain := open(t)

	took := bring(t, "app.a")
	expect(t, "A in front", "A")
	if at := time.Now(); echo(plain) == nil || time.Since(at) > time.Second {
		t.Fatal("a connection from before the VPN is not ended at once")
	}
	a := open(t)
	took2 := bring(t, "app.b")
	expect(t, "B in front", "B")
	b := open(t)
	if e := echo(a); e != nil {
		t.Fatal("A's connection did not stay with A: ", e)
	}
	// Opened with the TV's own Home, which asks for nothing first.
	show(t, "app.a")
	expect(t, "A again", "A")
	if e := echo(b); e != nil {
		t.Fatal("B's connection did not stay with B: ", e)
	}
	if e := echo(a); e != nil {
		t.Fatal(e)
	}
	t.Logf("changing the VPN took %v and %v", took, took2)
	if took > 100*time.Millisecond || took2 > 100*time.Millisecond {
		t.Fatal("slow")
	}
	rest := speed(t)
	show(t, "com.webos.app.home")
	expect(t, "on the way through Home", "A")
	show(t, "app.other")
	expect(t, "left", "R")
	if at := time.Now(); echo(a) == nil || time.Since(at) > time.Second {
		t.Fatal("a connection over a VPN no longer used is not ended at once")
	}

	// In standby there is no tunnel, and on waking the app in front has its own.
	show(t, "app.b")
	say(t, powerFile, `{"state": "Active Standby", "returnValue": true}`)
	time.Sleep(1200 * time.Millisecond)
	if _, e := net.InterfaceByName(iface + "0"); e == nil {
		t.Fatal("up in standby")
	}
	expect(t, "standby", "R")
	// What the download took is given back. While tunnels are up, how much they
	// keep depends on the system.
	for i := 0; memory(t, "VmRSS:") > rest*5/4; i++ {
		if i > 350 {
			t.Fatal("memory is kept: ", memory(t, "VmRSS:"), " kB, at rest it was ", rest)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("memory %d kB in standby", memory(t, "VmRSS:"))
	say(t, powerFile, `{"state": "Active", "returnValue": true}`)
	time.Sleep(1200 * time.Millisecond)
	expect(t, "awake", "B")

	// One for a home network beside one for everything.
	fine(t, "assign", "app.a", "")
	time.Sleep(50 * time.Millisecond)
	show(t, "app.other")
	fine(t, "networks", "L", "192.168.50.0/24, 192.168.41.9")
	expect(t, "only a home network", "R")
	home := func(what string) {
		t.Helper()
		// No web server there: it is reached where it refuses.
		if _, e := net.DialTimeout("tcp", "192.168.50.1:80", time.Second); e == nil || !strings.Contains(e.Error(), "refused") {
			t.Fatal(what, ": the home network is out of reach: ", e)
		}
	}
	home("for an app with no profile")
	bring(t, "app.b")
	expect(t, "B beside a home network", "B")
	home("beside B")
	show(t, "app.other")
	if r := run1(t, "", "networks", "L", "192.168.41.0/24"); r["arg"] != "192.168.41.0/24" || !strings.HasPrefix(r["key"].(string), "The TV's own network") {
		t.Fatal("the TV's own network: ", r)
	}
	if r, _ := ask(request{Do: "networks", ID: "L", Value: "192.168.41.0/24", Lang: "de"}); !strings.Contains(r["error"].(string), "192.168.41.0/24") || strings.HasPrefix(r["error"].(string), "The TV") {
		t.Fatal("in German: ", r)
	}
	fine(t, "assign", "app.b", "")

	// Two for some addresses each, at once and with nothing chosen. B is added
	// again, limited to one address; its server names itself there.
	time.Sleep(50 * time.Millisecond)
	fine(t, "networks", "L", web)
	if r := run1(t, conf("B", "0.0.0.0/0"), "add", "Two", "10.2.0.1"); r["error"] != nil {
		t.Fatal(r)
	}
	two := ""
	for _, p := range fine(t)["profiles"].([]interface{}) {
		if p := p.(map[string]interface{}); p["name"] == "Two" {
			two = p["id"].(string)
			if p["always"] != true || p["used"] != true {
				t.Fatal("not used by itself: ", p)
			}
		}
	}
	both := func(what, first, second string) {
		t.Helper()
		if w, n := way(t), nameAt("10.2.0.1"); w != first || n != second {
			t.Fatalf("%s: %s and %s, not %s and %s", what, w, n, first, second)
		}
	}
	both("two at once", "A", "B")
	if n := name(); n != "R" {
		t.Fatal("names by ", n)
	}
	if read(bootFile) != strings.TrimSpace(bootScript) {
		t.Fatal("not started with the TV for these alone")
	}
	say(t, powerFile, `{"state": "Active Standby", "returnValue": true}`)
	time.Sleep(1200 * time.Millisecond)
	if _, e := net.InterfaceByName(iface + "0"); e == nil {
		t.Fatal("up in standby")
	}
	say(t, powerFile, `{"state": "Active", "returnValue": true}`)
	time.Sleep(1200 * time.Millisecond)
	both("awake", "A", "B")
	// One is disconnected by hand, stays so in a new controller, and comes back.
	fine(t, "disconnect", "L")
	expect(t, "disconnected", "R")
	syscall.Kill(controller(t), syscall.SIGTERM)
	time.Sleep(500 * time.Millisecond)
	fine(t)
	both("the other alone", "R", "B")
	fine(t, "connect", "L")
	both("both again", "A", "B")
	fine(t, "disconnect", "L")
	fine(t, "delete", two)
	if _, e := net.InterfaceByName(iface + "0"); e == nil {
		t.Fatal("left up")
	}
	fine(t, "assign", "app.b", "B")

	// The one for everything else, under the apps' own.
	// L has A's keys, and a server takes no second greeting under one key within 20 ms.
	time.Sleep(50 * time.Millisecond)
	show(t, "app.other")
	fine(t, "connect", "A")
	expect(t, "by hand", "A")
	if s := fine(t); s["active"] != "A" || s["answered"] != true {
		t.Fatal(s)
	}
	bring(t, "app.b")
	expect(t, "an app over it", "B")
	show(t, "app.other")
	expect(t, "back", "A")

	// A controller that is killed leaves the TV with its own network, and the
	// next one goes on where it was.
	pid := controller(t)
	syscall.Kill(pid, syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond)
	expect(t, "killed", "R")
	os.Remove(bootFile)
	// Started by a service that has a connection open, as Luna's does.
	theirs, ours, e := os.Pipe()
	must(t, e)
	starter := exec.Command(program, "status")
	starter.ExtraFiles = []*os.File{ours}
	must(t, starter.Run())
	ours.Close()
	theirs.SetReadDeadline(time.Now().Add(time.Second))
	if _, e := theirs.Read(make([]byte, 1)); e != io.EOF {
		t.Fatal("the controller keeps the service's connection open: ", e)
	}
	theirs.Close()
	time.Sleep(200 * time.Millisecond)
	expect(t, "started again", "A")
	if read(bootFile) != strings.TrimSpace(bootScript) {
		t.Fatal("the boot script is not back")
	}
	fine(t, "disconnect")
	fine(t, "assign", "app.b", "")
	expect(t, "nothing chosen", "R")
	if read(resolvConf) != before {
		t.Fatal("DNS: ", read(resolvConf))
	}
	if _, e := net.InterfaceByName(iface + "0"); e == nil {
		t.Fatal("left up")
	}
	if _, e := os.Stat(bootFile); e == nil {
		t.Fatal("still started with the TV")
	}
	// Those of the killed one are over too, though nothing here clears them away.
	for _, pid := range strings.Fields(output("pidof", "tail")) {
		if s := read("/proc/" + pid + "/status"); s != "" && !strings.Contains(s, "zombie") {
			t.Fatal("still following the TV: ", s)
		}
	}

	if r := run1(t, "", "connect", "gone"); r["key"] != notFound {
		t.Fatal(r)
	}
	upload(t)
	if r := run1(t, conf("B", "10.0.0.0/8"), "add", " Added\n one ", "10.9.0.0/16"); r["error"] != nil || !strings.Contains(fmt.Sprint(r["profiles"]), "name:Added one networks:[10.9.0.0/16]") {
		t.Fatal(r)
	}
	if r := run1(t, "[Interface]\nPostUp = reboot\n", "add", "Bad"); r["arg"] != "PostUp" {
		t.Fatal(r)
	}
	fine(t, "rename", "B", "Films")
	if s := fmt.Sprint(fine(t)["profiles"]); !strings.Contains(s, "name:Films") || strings.Contains(s, "PrivateKey") {
		t.Fatal(s)
	}
	fine(t, "assign", "app.b", "B")
	bring(t, "app.b")
	expect(t, "B before it is deleted", "B")
	if n := len(fine(t, "delete", "B")["apps"].(map[string]interface{})); n != 0 {
		t.Fatal("an app has a deleted profile")
	}
	expect(t, "deleted while used", "R")
	syscall.Kill(controller(t), syscall.SIGTERM)
	time.Sleep(500 * time.Millisecond)
	out, _ := exec.Command("iptables", "-S").Output()
	if strings.Contains(string(out), chain) {
		t.Fatal("firewall: ", string(out))
	}
}
func output(program string, args ...string) string {
	b, _ := exec.Command(program, args...).Output()
	return string(b)
}
func controller(t testing.TB) int {
	all, _ := os.ReadDir("/proc")
	for _, d := range all {
		b, _ := os.ReadFile("/proc/" + d.Name() + "/cmdline")
		if string(b) == program+"\x00run\x00" {
			pid := 0
			fmt.Sscan(d.Name(), &pid)
			return pid
		}
	}
	t.Fatal("no controller")
	return 0
}

// speed downloads as fast as it can, and looks at what that takes. It returns
// the memory taken before, in kB.
func speed(t *testing.T) int {
	idle := memory(t, "VmRSS:")
	at := time.Now()
	r, e := http.Get("http://" + web + "/much")
	must(t, e)
	n, _ := io.Copy(io.Discard, r.Body)
	r.Body.Close()
	t.Logf("%.0f Mbit/s down; memory %d kB at rest, %d kB at most", float64(n)*8/1e6/time.Since(at).Seconds(), idle, memory(t, "VmHWM:"))
	return idle
}

// memory is what the controller takes now (VmRSS:) or took at most (VmHWM:), in kB.
func memory(t *testing.T, what string) (kb int) {
	for _, l := range strings.Split(read(fmt.Sprintf("/proc/%d/status", controller(t))), "\n") {
		if strings.HasPrefix(l, what) {
			fmt.Sscan(l[len(what):], &kb)
		}
	}
	return kb
}

func upload(t *testing.T) {
	page := fine(t, "upload")
	send := func(networks string, files ...string) (int, string) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for _, name := range files {
			f, _ := w.CreateFormFile("profile", name)
			io.WriteString(f, conf("A", "0.0.0.0/0"))
		}
		w.WriteField("networks", networks)
		w.Close()
		req, _ := http.NewRequest("POST", page["url"].(string), &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Accept-Language", "pl-PL,pl;q=0.9,en;q=0.8")
		r, e := http.DefaultClient.Do(req)
		must(t, e)
		defer r.Body.Close()
		text, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(text)
	}
	if code, text := send("<script>", "New.conf"); code != 400 || strings.Contains(text, "<script>") || !strings.Contains(text, `lang="pl"`) {
		t.Fatal("a bad network: ", code, text)
	}
	// One that is refused keeps neither the others out nor the page closed.
	if code, text := send("", "First.conf", "notes.txt"); code != 400 || !strings.Contains(text, "notes.txt: ") || !strings.Contains(text, "Dodano: First") || !strings.Contains(text, "<form") {
		t.Fatal("one of two: ", code, text)
	}
	if code, text := send("10.9.0.0/16", "New <b>.conf", "Other.conf"); code != 200 || strings.Contains(text, "<form") || strings.Contains(text, "<b>") {
		t.Fatal("upload: ", code, text)
	}
	s := fine(t, "status")
	if s["uploaded"] != page["session"] {
		t.Fatal("the app is not told")
	}
	if names := fmt.Sprint(s["profiles"]); !strings.Contains(names, "name:First") || !strings.Contains(names, "name:New <b>") || !strings.Contains(names, "name:Other") {
		t.Fatal(names)
	}
}
