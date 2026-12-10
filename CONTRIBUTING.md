# Contributing

Bug reports and pull requests are welcome.

- Keep the project dependency-free: Node.js standard library only.
- Run `npm test` before pushing; CI runs the same suite on Node 18–24.
- New collectors or endpoints come with a test in `test/`.
- Add a line under `Unreleased` in [CHANGELOG.md](CHANGELOG.md).

When reporting a bug, include the OS (or Android + Termux version), `node --version`, and the
output of `curl -s localhost:4120/healthz`.
