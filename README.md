# GlassTunnel VPN

A VPN for rooted LG TVs. It runs your own WireGuard and AmneziaWG profiles, several at once if you like: two Jellyfin servers in two homes, say, both open in one app, while everything else on the TV keeps its usual connection.

It works on its own, and together with [Glasshouse](https://github.com/rorygallagher2024/glasshouse), where you choose in a browser or with the remote which app uses which profile, such as one for YouTube and another for Jellyfin. GlassTunnel is a separate project, not a part of Glasshouse.

![GlassTunnel on the TV: three profiles, and a code to scan for adding another](docs/app.png)

**Status:** new, and tried on one TV so far, an OLED65C31LA on webOS 11.2.0. Reports from others are welcome in the issues.

## What you need

- A rooted LG TV with [Homebrew Channel](https://www.webosbrew.org/) and its root access on
- TV software with a TUN device (`/dev/net/tun`); GlassTunnel says so if there is none
- A `.conf` file from your VPN server or provider

## Install

Download the `.ipk` from the [latest release](https://github.com/Nougat00/GlassTunnel-VPN/releases/latest) and install it on the TV: with Glasshouse, on its **Apps** tab, or from a computer with [webOS Dev Manager](https://github.com/webosbrew/dev-manager-desktop). Then open it once, so that its service gets root access.

To update, install the newer `.ipk` over the old one in the same way and open GlassTunnel VPN once: an update takes the root access away. Profiles and choices stay.

## Add a profile

1. Open GlassTunnel VPN and choose **Add .conf files**. It shows a code to scan and its address.
2. Scan it with a phone, or open the address on a computer, on the same network, and choose your `.conf` files, several at once if you like. The address works once, for 10 minutes. The files travel unencrypted over your own network, so use one you trust.
3. For a server of your own, fill in **Only these addresses** with the server's address, such as `192.168.50.10`, or its whole network, `192.168.50.0/24`. For a VPN that all traffic should take, leave it empty. In the app, choose the profile and **Only these addresses** to change it later.

## The two kinds of profile

| | **Only these addresses** filled in | Left empty |
| :-- | :-- | :-- |
| For | Your own server, such as Jellyfin at home | A VPN provider, or another country |
| What goes through it | Only connections to those addresses | Everything the file allows, usually the whole internet |
| When | All the time the TV is on, for every app | While an app you gave it to is in front, or while you connect it yourself |
| How many at once | Any number | One |

### How one address goes through the VPN

Every connection an app opens has an address it goes to. The TV keeps a list of which way each address goes, and GlassTunnel adds a line to it for each profile:

| Address | Way |
| :-- | :-- |
| `192.168.50.0/24` | the VPN to the first home |
| `192.168.60.0/24` | the VPN to the second home |
| everything else | the TV's usual connection |

An app that opens `http://192.168.50.10:8096` is sent through the first VPN, and one that opens `http://192.168.60.10:8096` through the second. The app knows nothing of it: add both servers in it by these addresses. Netflix, YouTube and the rest go out as before.

- The two homes need different addresses. If both use `192.168.1.x`, change one router's network; the profile first in the list gets an address that both have.
- If your TV's own network has the same addresses as the server's, enter the server's own address rather than its network.
- The VPN server has to let you reach that address: it must be within the file's `AllowedIPs`.
- An app such as Netflix is not sent through a profile with addresses filled in, even if you give it that profile. It needs one that is left empty.

## Use a VPN

A profile with addresses filled in needs nothing more: it is on. One for all traffic you give to apps, or connect for the whole TV.

### For chosen apps, in Glasshouse

1. In a browser, open Glasshouse's **Apps** tab and find **Network → VPN for apps**. On the TV, open **Apps → VPN for apps** in Glasshouse.
2. Choose an app and the profile it uses.
3. **All other apps** is for everything you did not choose a profile for. Leave it without one to keep the usual connection there.

The VPN changes with the app on screen. Opened from Glasshouse Home, an app also waits a moment, up to 1.5 seconds, for its VPN's server to answer. Without Glasshouse, `assign` does the same: see [For other programs](#for-other-programs).

### For the whole TV, in GlassTunnel VPN

Choose a profile in the list, then:

- **Connect** or **Disconnect**. Connecting one for all traffic is the same as choosing it for **All other apps**. Apps with a profile of their own keep that.
- **Only these addresses** changes what goes through it.
- **Delete**, pressed twice, removes the profile and its keys from the TV.

### An example

Netflix should look as if it were in another home, and one app should reach Jellyfin servers in three:

| Profile | **Only these addresses** | Given to |
| :-- | :-- | :-- |
| First home | empty | Netflix and the Jellyfin app |
| Second home | `192.168.60.0/24` | nothing, it is always on |
| Third home | `192.168.70.10` | nothing, it is always on |

Netflix goes out through the first home. The Jellyfin app reaches the servers in all three: the most exact address wins, and what fits neither of the other two goes to the first home. YouTube, with no profile, keeps the TV's usual connection.

### What the states mean

| State | Meaning |
| :-- | :-- |
| **Connected** | In use, and the VPN server has answered |
| **Waiting for the VPN server** | The server has not answered yet, or no longer does. A profile without `PersistentKeepalive` may show it until something uses the VPN |
| **Ready** | The server has answered, and the VPN waits for an app that has it |
| **Off** | Disconnected, or no app has it |

## Good to know

- With addresses filled in, the profile's DNS servers are not used, so give apps your server's address as a number.
- At its first start, GlassTunnel asks Homebrew Channel to let its service run as root, which setting up a VPN needs.
- Scripts in a profile (`PostUp` and the like), `Table`, `SaveConfig` and `FwMark` are refused.
- Profiles are kept in `/var/lib/webosbrew/glasstunnel/profiles`, readable by root only. Profiles of Koster, which GlassTunnel grew out of, are copied at the first start and left where they are.
- What you connect or disconnect stays so after a restart. Disconnecting puts the routes and DNS back, and so does standby until the TV wakes.
- While any profile is in use or an app has one, a small script in `/var/lib/webosbrew/init.d` starts GlassTunnel with the TV. It goes when there is none, or at the next start after GlassTunnel is uninstalled.

## Several VPNs at once

A TV has one table of routes, and LG's web apps share one network process, so traffic can't be told apart by app. What GlassTunnel does instead:

- GlassTunnel follows the app on screen. Every profile that an app has gets a tunnel of its own, kept ready while the TV is on. A ready tunnel sends nothing, and using it is only a change of routes, well under a millisecond.
- Profiles for some addresses are in use all the time, beside each other and beside one for everything.
- Of profiles for everything, one at a time takes the TV's traffic: that of the app in front, or else the one connected in GlassTunnel. An app in the background that opens a new connection uses it too. It stays for five minutes on a Home screen, and goes at once when another app opens.
- Connections stay on the VPN they were opened on, even where two providers gave you the same address. One that no longer has a VPN is ended at once, so the app opens it again the new way.
- Names are looked up with the DNS servers of the VPN that takes the traffic. If it has no IPv6, neither has the TV meanwhile, so nothing goes around it.

## What it takes from the TV

Measured on the OLED65C31LA, with three VPNs connected at once:

| | Processor, of all four cores | Memory |
| :-- | :-- | :-- |
| Nothing going through them | about 0.03% | 20 MB of 2 GB |
| A download at 36 to 52 Mbit/s | about 9 to 13% | 20 MB |

The load follows the traffic, not the number of VPNs. In that download the processor had room to spare, so the connection at the other end is likely what set the speed: a film from a home server can only come as fast as that home can upload. In standby the tunnels are taken down.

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

Every answer has `profiles`, each with its `state` (`off`, `ready`, `waiting` or `connected`), whether it is `used`, whether it is `wide` (takes the TV's other traffic too) or `always` in use for its own addresses, the bytes `down` and `up`, and a `problem` where it cannot start; `apps`, the profile of each app; `active`, that of everything else; and an `error` if there was one, in the language asked for with `lang`. Keys and servers' addresses are never in it.

Over SSH, the controller takes `status`, `connect ID`, `disconnect [ID]`, `assign APP [ID]`, `add NAME [NETWORKS] < profile.conf`, `networks ID [NETWORKS]`, `rename ID NAME` and `delete ID`:

```sh
/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime/glasstunnel status
```

## Contributing

GlassTunnel is free and open source, and help is welcome: see [CONTRIBUTING](CONTRIBUTING.md).

## Licences

GlassTunnel is under the [MIT licence](LICENSE). The VPN engine and libraries in it are by others, under their own licences: see [licenses](licenses). WireGuard is a registered trademark of Jason A. Donenfeld.
