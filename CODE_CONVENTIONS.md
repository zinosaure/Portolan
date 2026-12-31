# Code conventions

These rules hold for the whole repository, whoever writes: a person or a program. How to approach a change is in
[AGENTS.md](AGENTS.md); this file only says how the code is written.

## Everywhere

- **English**, for names, comments, commits and documents. French lives in the translations only.
- **Extend before adding.** What exists is a base to enrich: look for the class or the function that already does
  half of it.
- **Compact code**: no temporary variable that serves once, no abstraction for a single use.
- **Names that say what the thing is.** Whole words, no abbreviation (`progress`, not `prog`). A one-letter name is
  only for a receiver, an index, or a lambda that fits on its line.
- **Braces, always**, even around one line.
- **A blank line before `if`, `for`, `while`, `switch`, `try`, `return` and `throw`**, unless it opens the block.
  In Go, the `if` that checks the line just above stays with it.
- **Four columns** for a level. Go keeps the tabs of `gofmt`.
- **Comments say why**, not what: the constraint, the trap, the thing one would undo by mistake. No comment that
  repeats the next line.
- **What is replaced is deleted**, from the screen to the storage. No old path kept just in case.

```java
// NO
if (server.paired()) return false;

// YES
if (server.paired()) {
    return false;
}
```

## The server (Go)

- **The standard library only.** A dependency is a decision to discuss first.
- `gofmt` and `go vet` are clean, tests pass with `-race`: `docker build --target test server` checks all three.
- **No path from outside reaches the disk directly**: always through `reach`, `ready`, `openFile` or `exactly`
  (`folders.go`). They open first and check afterwards where it really is, since a link can change between the two. A job
  does it again when it starts: the folder may no longer be the one of the order.
- **No address from outside is fetched directly**: always with the client of `NewClient` (`fetch.go`), which refuses the
  internal network. In a job, that is `m.out(ctx)`: the one of Gluetun, when the page was seen through it.
- **No program opens a file from the internet directly**: always through `confined()` (`confine.go`), with the list of the
  files it needs and nothing around them.
- **Nothing that comes from outside is held whole in memory without a limit**, nor what a program prints about it.
- An operation of the app that touches a folder is named in `touched()` (`guard.go`), or a protected folder leaks.
- Errors meant for the phone are short sentences in English, translated in `messages.go`. `TestMessages` fails when
  one has no French.
- Files that hold keys or cookies are written by `writeJSON` or `editJSON`: in one go, readable by their owner only.

## The app (Java)

- Java 17, no Kotlin, no layout file: the screens are built in code with `Ui.java`.
- **Menus, questions and messages are `Sheet.java`**, never `PopupMenu` nor `AlertDialog`: each maker draws Android's
  own in its way, and Samsung laid the icons over the texts.
- **Every icon that is a button is `Ui.button`**, so that they line up from one screen to the next. Icons are drawn for
  Portolan: do not take those of another app.
- **One main button** (`Ui.primary`), the whole width; the others are ghosts (`Ui.secondary`): their text alone.
- Colours come from the look (`R.attr.look_…`), never written in a screen: there are three looks, light and dark.
- Nothing slow on the UI thread. `Server.call` answers there, and works elsewhere.

## Texts

They are for someone who installs Portolan at home and is not a programmer.

- Every text is in `values/strings.xml` (English) **and** `values-fr/strings.xml` (French, "vous"), in the same commit.
- One sentence that says what the thing does. A second one only for a consequence to know before tapping.
- The words of the reader, one name for each thing: the "server", not the container, the daemon or the PC.
- An error says what happened, then what to do.
- No long dash between two words: a colon, a comma or parentheses.

## Tests

- A bug that is fixed gets the test that would have caught it.
- The tests use the real thing whenever it can run: a real `ffmpeg`, a real kernel, a real emulator tapped the way a
  finger does. What was only seen in a real browser or on a real phone is said in the comment of the code it led to.
- Never skip or weaken a test to make it pass.

## Settings and secrets

- Settings are environment variables that begin with `PORTOLAN_`, explained in `.env.example`.
- No secret in the repository, in a log, on a command line or in an address.
- No address, name or path of someone's home, not even in a test: use `192.0.2.0/24`, `example.com` and `/home/me`.

## Commits and versions

- [Conventional Commits](https://www.conventionalcommits.org): `feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`. The
  message says **why**.
- `VERSION` is the only version number, for the server and the app. It only changes for a release, see the `release`
  skill. [Semantic Versioning](https://semver.org).
- What a user can notice gets its line under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md), in the same commit.
