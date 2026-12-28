module glasstunnel

go 1.25.0

require (
	github.com/amnezia-vpn/amneziawg-go/v3 v3.0.0-00010101000000-000000000000
	github.com/vishvananda/netlink v1.3.1
	golang.org/x/crypto v0.42.0
	golang.org/x/sys v0.36.0
)

require (
	github.com/vishvananda/netns v0.0.5 // indirect
	golang.org/x/net v0.44.0 // indirect
)

// The engine as published, less what a TV does not need, with one limit
// changed: see engine/README.md.
replace github.com/amnezia-vpn/amneziawg-go/v3 => ./engine
