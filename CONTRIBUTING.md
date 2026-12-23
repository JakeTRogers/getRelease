# Contributing

## Run the tests

```sh
go test ./...
```

To run them as pre-commit and CI do, with the race detector and the coverage minimum:

```sh
scripts/test-coverage.sh
```

That writes `coverage.out`. To see which lines it covers:

```sh
go tool cover -html=coverage.out
```

## Set up the hooks

[pre-commit](https://pre-commit.com/) checks every commit:

- **golangci-lint** lints the Go code and formats it with `gofumpt`. If it changes a file, stage the change and commit again.
- **go mod tidy** fails if `go.mod` or `go.sum` is untidy. Run `go mod tidy` to fix them.
- **go test** runs every test with the race detector, and fails if coverage of the whole project is below the minimum set in `scripts/test-coverage.sh`.
- **shellcheck** lints the shell scripts.
- **shfmt** formats the shell scripts, with the indentation set in `.editorconfig`. If it changes a file, stage the change and commit again.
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

CI repeats the lint, tidy, test, coverage and shell script checks on every pull request. To skip the hooks for one commit, use `git commit --no-verify`.

## Redraw the README's demo

The terminal at the top of the README is an SVG drawn by a script. Edit the lines in `.github/assets/demo.py`, then run it:

```sh
python3 .github/assets/demo.py
```
