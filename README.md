# GlassTunnel

A VPN for rooted LG TVs. It runs your own WireGuard and AmneziaWG profiles, several at once if you like, and can send only your server's network through the VPN while everything else on the TV keeps its usual connection.

It works on its own, and together with [Glasshouse](https://github.com/rorygallagher2024/glasshouse), where you choose in a browser or with the remote which app uses which profile, such as one for YouTube and another for Jellyfin. GlassTunnel is a separate project, not a part of Glasshouse.

![GlassTunnel on the TV: three profiles, and a code to scan for adding another](docs/app.png)

**Status:** new, and tried on one TV so far, an OLED65C31LA on webOS 11.2.0. Reports from others are welcome in the issues.

## What you need

- A rooted LG TV with [Homebrew Channel](https://www.webosbrew.org/) and its root access on
- TV software with a TUN device (`/dev/net/tun`); GlassTunnel says so if there is none
- A `.conf` file from your VPN server or provider

## Install

Download the `.ipk` from the [latest release](https://github.com/Nougat00/GlassTunnel/releases/latest) and install it on the TV: with Glasshouse, on its **Apps** tab, or from a computer with [webOS Dev Manager](https://github.com/webosbrew/dev-manager-desktop).

## Add a profile

1. Open GlassTunnel and choose **Add .conf files**. It shows a code to scan and its address.
2. Scan it with a phone, or open the address on a computer, on the same network, and choose your `.conf` files, several at once if you like. The address works once, for 10 minutes. The files travel unencrypted over your own network, so use one you trust.
3. To send only some traffic through the VPN, fill in **Only these networks**: `192.168.50.0/24` for a home network, `192.168.50.10` for one server. In the app, choose the profile and **Networks** to change it later.

If your TV's network has the same addresses as the server's, enter the server's own address rather than its network.

**Connected** means the VPN server has answered. **Waiting for the VPN server** means it has not, yet; a profile without `PersistentKeepalive` may show it until something uses the VPN.

## Good to know

- With networks filled in, the profile's DNS servers are not used, so give apps your server's address as a number.
- At its first start, GlassTunnel asks Homebrew Channel to let its service run as root, which setting up a VPN needs. An update takes that away, so open GlassTunnel once after each.
- Scripts in a profile (`PostUp` and the like), `Table`, `SaveConfig` and `FwMark` are refused.
- Profiles are kept in `/var/lib/webosbrew/glasstunnel/profiles`, readable by root only. Profiles of Koster, which GlassTunnel grew out of, are copied at the first start and left where they are.
- The profile you connect stays chosen after a restart. Disconnecting puts the routes and DNS back, and so does standby until the TV wakes.
- While a profile is connected or an app has one, a small script in `/var/lib/webosbrew/init.d` starts GlassTunnel with the TV. It goes when nothing is chosen, or at the next start after GlassTunnel is uninstalled.

## Several VPNs at once

A TV has one table of routes, and LG's web apps share one network process, so traffic can't be told apart by app. What GlassTunnel does instead:

- GlassTunnel follows the app on screen. Every profile in use has a tunnel of its own, kept ready while the TV is on. A ready tunnel sends nothing, and using it is only a change of routes, well under a millisecond.
- A profile for some networks, such as your home, works beside any other.
- Of profiles for everything, one at a time takes the TV's traffic: that of the app in front, or else the one connected in GlassTunnel. An app in the background that opens a new connection uses it too. It stays for five minutes on a Home screen, and goes at once when another app opens.
- Connections stay on the VPN they were opened on, even where two providers gave you the same address. One that no longer has a VPN is ended at once, so the app opens it again the new way.
- Names are looked up with the DNS servers of the VPN that takes the traffic. If it has no IPv6, neither has the TV meanwhile, so nothing goes around it.

## Languages

Arabic, Brazilian and European Portuguese, Czech, Dutch, English, Finnish, French, German, Hungarian, Italian, Lithuanian, Polish, Russian, Serbian, Spanish, Swedish, Turkish and Vietnamese, following the TV's language. They are in `backend/i18n`, one file each, and corrections are welcome.

## Build and test

Needs Python 3 and Go 1.21 or later, which fetches the version named in `build.py`. The same source gives the same files in the package.

```sh
python3 build.py          # dist/*.ipk
python3 build.py --test   # reading and limiting profiles
node tests/service.cjs    # the Luna service
node tests/app.cjs        # the app with the remote's keys, once built; needs jsdom
sh tests/linux.sh         # two VPN servers and a TV in networks of their own; needs Docker
```

The VPN engine is [amneziawg-go](https://github.com/amnezia-vpn/amneziawg-go), at the version and checksum in `backend/go.mod` and `go.sum`. The build changes one constant in a copy of it, `LIMIT` in `build.py`, so that it holds a limited number of packets in memory.

## For other programs

The Luna service `io.github.nougat00.glasstunnel.service` answers GlassTunnel's own app, and these four also programs that run as root, such as Glasshouse. Other apps are refused.

| Method | Payload | What it does |
| :-- | :-- | :-- |
| `status` | | The answer below |
| `assign` | `app`, `id` | The profile an app uses from now on, or that of everything else where `app` is left out. Without `id`, none |
| `prepare` | `app`, `wait` | For a launcher about to open an app: puts its VPN to use and answers once the server has, or after `wait` milliseconds |
| `upload` | | Adds `url`, a page that takes `.conf` files, once, for 10 minutes |

```sh
luna-send -n 1 luna://io.github.nougat00.glasstunnel.service/assign '{"app":"youtube.leanback.v4","id":"PROFILE_ID"}'
```

Every answer has `profiles`, each with its `state` (`off`, `ready`, `waiting` or `connected`), whether it is `used`, whether it is `wide` (takes the TV's other traffic too), the bytes `down` and `up`, and a `problem` where it cannot start; `apps`, the profile of each app; `active`, that of everything else; and an `error` if there was one, in the language asked for with `lang`. Keys and servers' addresses are never in it.

Over SSH, the controller takes `status`, `connect ID`, `disconnect`, `assign APP [ID]`, `add NAME [NETWORKS] < profile.conf`, `networks ID [NETWORKS]`, `rename ID NAME` and `delete ID`:

```sh
/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime/glasstunnel status
```

## Contributing

GlassTunnel is free and open source, and help is welcome: see [CONTRIBUTING](CONTRIBUTING.md).

## Licences

GlassTunnel is under the [MIT licence](LICENSE). The VPN engine and libraries in it are by others, under their own licences: see [licenses](licenses). WireGuard is a registered trademark of Jason A. Donenfeld.
