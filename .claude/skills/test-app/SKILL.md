---
name: test-app
description: Build and test Portolan's server and Android app, in containers. Use after any change to server/ or android/, before saying that it works.
---

# Test the server and the app

```sh
docker build --target test server            # gofmt, vet, every test with -race: about a minute
cd android
docker compose run --rm build                # the APKs: half a minute once the caches are warm
docker compose run --rm test                 # all the suites of test/run.sh: in an emulator, about 80 minutes
docker compose run --rm test bash test/run.sh files.py      # only one of them
docker compose run --rm test bash test/run.sh youtube.py    # the real YouTube, apart since the site changes
```

Screenshots of each step are in `android/test/out/`, with `failure.png` for the last failure, and the logs of the
server, the site and the phone. Look at the pictures: a test that passes does not say that a screen is well laid out.

## Traps

- **The emulator tests the APK that was built last**, not the sources: run `build` first.
- **One run at a time**: the network of the test has a fixed address, `10.0.2.2`, which is how the emulator calls its
  host.
- **A suite that fails leaves things behind** (files, a cloud, a paired phone), and the ones after it then fail too: look at the first failure, and run them in their usual order.
- **A title and a button with the same words**: the test taps the title. So do people: give the button its own word.
- **`uiautomator` waits for a still screen**, which a playing film never is: such buttons are tapped by position.
- **A tap during a transition goes nowhere.** That is what the short sleeps are for.
- **The emulated camera** glues its picture to the left: the code to scan is placed in the left part of it.
- **Texts in the tests are those of `values/strings.xml`**: changing one breaks the test that taps it.
- `test/exits.py` needs WireGuard in the kernel of the machine for its second half, and says so when it is missing. `test/gluetun.py` stands
  in for Gluetun, `test/kdrive.py` for a kDrive, `test/dav.py` for a WebDAV. `test/apps.py` has three containers with small applications, see `docker-compose.yaml`: `docker compose build test-app-words` after a
  change of `apps/`. `test/out/names.txt` lists every name the phone looked up.
