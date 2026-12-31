# Contributing

Bug reports, ideas and pull requests are welcome, in English or in French.

## Before you open a pull request

- **Read [CODE_CONVENTIONS.md](CODE_CONVENTIONS.md)** for how the code is written, and [AGENTS.md](AGENTS.md) for how
  a change is made here, whether you are a person or a program.
- **For anything large, open an issue first**, so that no one works for nothing.
- **One subject per pull request.** Say what it fixes or adds, and how you checked it.
- **Run the tests** of what you changed. Everything runs in Docker, nothing is installed on your machine:

  ```sh
  docker build --target test server                       # the server
  cd android && docker compose run --rm build             # the app
  docker compose run --rm test                            # the app, touched in an emulator: about an hour
  ```

- **Every text exists in English and in French.** If you do not speak one of them, say so: we will help.
- **Nothing that breaks a digital lock**, and no code you have no right to share.

By contributing, you agree that your work is published under the [MIT licence](LICENSE).
