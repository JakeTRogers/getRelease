# Contributing

## Run the tests

```sh
go test ./...
```

For a coverage report:

```sh
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

## Set up the hooks

[pre-commit](https://pre-commit.com/) checks every commit:

- **golangci-lint** lints the Go code.
- **go test** runs every test with the race detector.
- **go test coverage** fails if less than 80% of the whole project is covered.
- **commitizen** checks that the message is a [Conventional Commit](https://www.conventionalcommits.org/).
- Smaller checks cover YAML, JSON, whitespace and large files.

```sh
pip install pre-commit  # if you don't have it yet
pre-commit install
```

To run them on every file, without committing:

```sh
pre-commit run --all-files
```

To skip them for one commit, use `git commit --no-verify`.

## Redraw the README's demo

The terminal at the top of the README is an SVG drawn by a script. Edit the lines in `.github/assets/demo.py`, then run it:

```sh
python3 .github/assets/demo.py
```
