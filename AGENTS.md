# Working on Portolan

For any agent, and any person, about to change something here.

| File | What is in it |
| --- | --- |
| [README.md](README.md) | what Portolan is, for those who install it |
| [CODE_CONVENTIONS.md](CODE_CONVENTIONS.md) | how the code is written: **read it before the first line** |
| [SKILLS.md](SKILLS.md) | the procedures: test the app, look at the page, release |
| [MEMORY.md](MEMORY.md) | the owner's decisions and the facts that are costly to find again |
| [JOURNAL.md](JOURNAL.md) | what was done, when and why |
| [TROUBLESHOOTS.md](TROUBLESHOOTS.md) | problems already met: look there before searching |
| [CHANGELOG.md](CHANGELOG.md) | what changed, for those who use it |
| [docs/architecture.md](docs/architecture.md) | how it works inside |
| [docs/roadmap.md](docs/roadmap.md) | what comes next, in which order |

## Before changing anything

- Read the code around it, and [MEMORY.md](MEMORY.md): past decisions are constraints, not suggestions. When one looks
  wrong, say so; do not undo it alone.
- Look for where the logic already is, and extend it. Touch as few files as possible.
- For a large change, write the plan first.
- When a request is ambiguous, do all that does not depend on the answer, then ask, with three options at most.

## What must never happen

- **Portolan reaches the internal network for someone else.** See the three "never directly" rules of the server in
  [CODE_CONVENTIONS.md](CODE_CONVENTIONS.md).
- **A digital lock (DRM) gets broken.**
- **The pairing page becomes reachable from the internet.** Whoever sees the code gets in. It is not on the port of the phones, and
  stays apart.
- **A secret, or anything about someone's home, enters the repository.** Its history will be public for good.
- **Closed code gets in.** The owner has another project, GameFlex, part of which is closed (its video gateway,
  streamex, Remote Play). None of it may be read for, copied to or paraphrased in Portolan.
- **Something is installed on the machine.** Tools run in containers.

## Once it is written

1. Run the tests of what changed, and look at it for real: a page in a browser, a screen in the emulator. Code that
   only compiles is not done.
2. Say faithfully what happened: a test that fails is told with its output, a step that was skipped is told too.
3. Update, in the same commit: [CHANGELOG.md](CHANGELOG.md) if a user can notice, [JOURNAL.md](JOURNAL.md) for a decision or a
   step, [TROUBLESHOOTS.md](TROUBLESHOOTS.md) for a trap that cost time, [MEMORY.md](MEMORY.md) for a decision of the owner.
4. Commit with a message that says why.

Publishing (an image, a release, the visibility of the repository) needs the owner's agreement, each time.
