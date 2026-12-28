# Contributing to GlassTunnel

Bug reports, fixes and translations are welcome. For a larger change, open an issue first, so we can agree on it before you spend time on it.

## Reporting a problem

Say which TV and webOS version you have, what you did and what happened. Leave out your `.conf` file: it holds your keys. What the controller says of itself has neither keys nor servers' addresses in it, but it does have the names of your profiles and networks:

```sh
/media/developer/apps/usr/palm/services/io.github.nougat00.glasstunnel.service/runtime/glasstunnel status
```

## Where things are

| Folder | What is in it |
| :-- | :-- |
| `backend` | The controller, in Go: profiles, tunnels, routes, DNS and following the app on screen |
| `backend/i18n` | Translations, from English to each language, one file a language |
| `service` | The Luna service between the app, or Glasshouse, and the controller |
| `app` | The app on the TV |
| `tests`, `build.py` | Tests and the build |

## Changing something

1. Fork the repository and make a branch.
2. Run the tests in the [README](README.md#build-and-test). Add one for what you fix, where that can be tested.
3. Try it on a TV if you have one, and say which in the pull request.

A few things to keep to:

- The app and the service run on old TVs too: write them in ES5, without libraries.
- New or changed English text needs its translation in every file in `backend/i18n`.
- Keys and servers' addresses must never reach a log, an answer or a command line.

What you contribute is under the [MIT licence](LICENSE), as the rest is.
