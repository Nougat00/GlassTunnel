# Contributing to GlassTunnel VPN

Bug reports, fixes and translations are welcome. For a larger change, open an issue first, so we can agree on it before you spend time on it.

## Reporting a problem

Say which TV and webOS version you have, what you did and what happened. Leave out your `.conf` file: it holds your keys. What the controller says of itself has neither keys nor servers' addresses in it, but it does have the names of your profiles and networks:

```sh
/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime/glasstunnel status
```

## Where things are

| Folder | What is in it |
| :-- | :-- |
| `backend` | The controller, in Go; its files are below |
| `backend/i18n` | Translations, from English to each language, one file a language |
| `service` | The Luna service between the app, or Glasshouse, and the controller |
| `app` | The app on the TV |
| `tests`, `build.py` | Tests and the build |

In `backend`:

| File | What is in it |
| :-- | :-- |
| `main.go` | The command line, and how the program starts |
| `server.go` | The controller's socket, and the work it does by itself |
| `control.go` | Which tunnels are up and in use, and what a request does |
| `apps.go` | Which app uses which profile, and following the app on screen |
| `profiles.go`, `profile/` | The profiles on the TV, and reading a `.conf` file |
| `tunnel.go`, `pipe.go` | One tunnel, and keeping connections on the tunnel they were opened on |
| `net.go` | Routes, firewall and DNS |
| `upload.go`, `upload.html` | The page that takes files |

A request goes from the app or Glasshouse through `service/service.js` to `server.go`, and from there to `control.go`.

The app has the look of Glasshouse's TV app, and the two use the same words for the same things. Keep it that way.

## Changing something

1. Fork the repository and make a branch.
2. Run the tests in the [README](README.md#build-and-test). Add one for what you fix, where that can be tested.
3. Try it on a TV if you have one, and say which in the pull request.

A few things to keep to:

- The app and the service run on old TVs too: write them in ES5, without libraries.
- New or changed English text needs its translation in every file in `backend/i18n`.
- Keys and servers' addresses must never reach a log, an answer or a command line.

## Making a release

1. Set the version in `app/appinfo.json` and push a tag of the same name, such as `v1.2.0`. The tests run, and GitHub makes a draft release with the package and its manifest.
2. Install that package on a TV, and publish the draft once it works.

What you contribute is under the [MIT licence](LICENSE), as the rest is.
