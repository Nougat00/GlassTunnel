package main

import (
	"os"
	"regexp"
	"sort"
	"strings"

	"glasstunnel/profile"
)

// The profiles on the TV: ID.conf as it was added, ID.name, and ID.networks
// where the owner limited it.

// Koster, which GlassTunnel grew out of, keeps its profiles here.
const koster = "/var/lib/webosbrew/koster/profiles"

const maxConf = 200 << 10

var badFile = profile.Fail{Key: "Choose a .conf file under 200 KB."}

// entry is a profile as the app and other programs are told of it.
type entry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Networks []string `json:"networks"`
	// off, ready, waiting for the server, or connected.
	State string `json:"state"`
	// Used is whether traffic is sent to it.
	Used bool `json:"used"`
	// Wide is whether it takes the TV's other traffic too, not only its networks.
	Wide bool `json:"wide"`
	// Always is whether it is used all the time, for its networks.
	Always bool  `json:"always"`
	Down   int64 `json:"down"`
	Up     int64 `json:"up"`
	// Problem is why it is not up, as error and key are.
	Problem string `json:"problem,omitempty"`
}

var idOK = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")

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

// load reads a profile and limits it to the networks chosen for it.
func load(id string) (profile.Settings, error) {
	raw, e := os.ReadFile(profiles + "/" + id + ".conf")
	if e != nil {
		return profile.Settings{}, profile.Fail{Key: notFound}
	}
	p, e := profile.Parse(string(raw))
	if e != nil {
		return p, e
	}
	networks, e := profile.Networks(read(profiles + "/" + id + ".networks"))
	if e != nil {
		return p, e
	}
	return p, p.Limit(networks, localNetworks())
}

// narrow says whether a profile is good and for only some networks.
func narrow(id string) bool {
	p, e := load(id)
	return e == nil && !p.Wide()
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
