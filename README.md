# GlassTunnel

A VPN for rooted LG TVs. It runs your own WireGuard and AmneziaWG profiles, several at once if you like, and can send only your server's network through the VPN while everything else on the TV keeps its usual connection.

It works on its own, and together with [Glasshouse](https://github.com/rorygallagher2024/glasshouse), which can give each app a profile of its own, such as one for YouTube and another for Jellyfin, and manage the profiles in a browser. GlassTunnel is a separate project, not a part of Glasshouse.

**Status:** 1.0.0 is the first release, tried on one TV so far, an OLED65C31LA on webOS 11.2.0. Reports from others are welcome in the issues.

## What you need

- A rooted LG TV with [Homebrew Channel](https://www.webosbrew.org/) and its root access on
- TV software with a TUN device (`/dev/net/tun`); GlassTunnel says so if there is none
- A `.conf` file from your VPN server or provider

## Install

Download the `.ipk` from the [latest release](https://github.com/Nougat00/GlassTunnel/releases/latest) and install it on the TV: with Glasshouse, on its **Apps** tab, or from a computer with [webOS Dev Manager](https://github.com/webosbrew/dev-manager-desktop).

## Add a profile

1. Open GlassTunnel and choose **Add profile**. It shows an address.
2. Open the address on a computer or phone on the same network and choose your `.conf` file. The address works once, for 10 minutes. The file travels unencrypted over your own network, so use one you trust.
3. To send only some traffic through the VPN, fill in **Only these networks**: `192.168.50.0/24` for a home network, `192.168.50.10` for one server. **Networks** in the app changes it later.

If your TV's network has the same addresses as the server's, enter the server's own address rather than its network.

**Connected** means the VPN server has answered. **Waiting for the VPN server** means it has not, yet; a profile without `PersistentKeepalive` may show it until something uses the VPN.

## Good to know

- With networks filled in, the profile's DNS servers are not used, so give apps your server's address as a number.
- At its first start, GlassTunnel asks Homebrew Channel to let its service run as root, which setting up a VPN needs.
- Scripts in a profile (`PostUp` and the like), `Table`, `SaveConfig` and `FwMark` are refused.
- Profiles are kept in `/var/lib/webosbrew/glasstunnel/profiles`, readable by root only. Profiles of Koster, which GlassTunnel grew out of, are copied at the first start and left where they are.
- Disconnecting, or restarting the TV, puts the routes and DNS back.

## Several VPNs at once

A TV has one table of routes, and LG's web apps share one network process, so traffic can't be told apart by app. What GlassTunnel does instead:

- Every profile in use has a tunnel of its own, kept ready. A ready tunnel sends nothing, and using it is only a change of routes, well under a millisecond.
- A profile for some networks, such as your home, works beside any other.
- Of profiles for everything, one at a time takes the TV's traffic: that of the app in front, or else the one connected in GlassTunnel. An app in the background that opens a new connection uses it too.
- Connections stay on the VPN they were opened on, even where two providers gave you the same address. One that no longer has a VPN is ended at once, so the app opens it again the new way.
- Names are looked up with the DNS servers of the VPN that takes the traffic. If it has no IPv6, neither has the TV meanwhile, so nothing goes around it.

## Languages

Arabic, Brazilian and European Portuguese, Czech, English, Finnish, French, German, Hungarian, Italian, Lithuanian, Polish, Russian, Serbian, Spanish, Swedish, Turkish and Vietnamese, following the TV's language. They are in `backend/i18n`, one file each, and corrections are welcome.

## Build and test

Needs Python 3 and Go 1.25.

```sh
python3 build.py                  # dist/*.ipk
(cd backend && go test ./profile) # reading and limiting profiles
                                  # (the rest of the Go tests run in linux.sh)
node tests/app.cjs                # the app with the remote's keys; needs jsdom
sh tests/linux.sh                 # two VPN servers and a TV in networks of their own; needs an arm64 Docker
```

## For other programs

The controller answers in JSON and has to run as root. It starts when first asked, and ends by itself a minute after it has nothing to do.

```sh
R=/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime
$R/glasstunnel status
$R/glasstunnel connect PROFILE_ID
$R/glasstunnel disconnect
$R/glasstunnel add NAME [NETWORKS] < profile.conf
$R/glasstunnel networks PROFILE_ID [NETWORKS]
$R/glasstunnel rename PROFILE_ID NAME
$R/glasstunnel delete PROFILE_ID
```

Every answer has `profiles`, each with its `state` (`off`, `ready`, `waiting` or `connected`), whether it is `used`, whether it is `wide` (takes the TV's other traffic too), and the bytes `down` and `up`; `active`, the one connected by hand; and an `error` if there was one. Keys and servers' addresses are never in it.

While it runs it takes the same requests on the socket `/var/run/glasstunnel/control`, one JSON object a line, such as `{"do":"status"}` or `{"do":"networks","id":"…","value":"10.0.0.0/8"}`. This one is only there:

```json
{"do":"apps","ready":["ID1","ID2"],"use":["ID2"],"front":"ID1"}
```

It says all that apps need at the moment: tunnels to keep ready, those to use, and the one of the app in front, which comes first. What is left out is taken down. `{"do":"wait","id":"ID1","wait":2000}` then answers once that profile's server has, or after so many milliseconds.

## Licences

GlassTunnel is under the [MIT licence](LICENSE). The VPN engine and libraries in it are by others, under their own licences: see [licenses](licenses). WireGuard is a registered trademark of Jason A. Donenfeld.
