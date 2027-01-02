# TOD - TheOneDev CLI Tool

TOD (**T**he**O**ne**D**ev) is a powerful command-line tool for OneDev 16.9.5+
that streamlines your development workflow by letting you run CI/CD jobs
against local changes, check out pull requests into a local working
directory, query and edit issues/PRs/builds, and drive all of the above from
AI agents via shipped skill files.

## Features

- **Query and edit OneDev entities** — issues, pull requests, and builds —
  directly from the shell.
- **Inspect build diagnostics** including logs, recent changes, and code
  problem reports.
- **Run CI/CD jobs against local changes, branches, or tags** with real-time
  log streaming (`tod build run --local`, `--branch`, or `--tag`).
- **Check out issues and pull requests** locally (`tod issue checkout`,
  `tod pr checkout`), including already retrieved submodules.
- **Check and migrate `.onedev-buildspec.yml`** to the latest version
  (`tod build check-spec`).
- **Agent skills** under [`skills/`](skills/) that teach Claude Code, Cursor,
  and other SKILL.md-aware agents to drive OneDev workflows via `tod`.
- **Cross-platform support** (Windows, macOS, Linux).

## Stacked pull requests

Push the branches with Git, then target the parent's source branch when
creating each child PR. In this example, the API PR targets `core` and
OneDev assigns it number 102.

```bash
git push -u origin core api
tod pr create "Extract shared service" --source-branch core
tod pr create "Expose HTTP API" --source-branch api --target-branch core
tod pr stack 102
tod pr rebase 102 --parents --dry-run
```

From another clone, `tod pr checkout 102` creates or refreshes the local
source branch and switches to it when safe. `tod pr sync 102` refreshes an
existing source branch and keeps your checkout. If the PR has diverged,
`tod pr sync 102 --rebase-local` can replay local commits after a verified
previous PR head without pushing or stashing. To inspect or rebase
outside a checkout, use a qualified reference such as `tod pr stack team/app#102`.

Checkout, sync and rebase default to one PR. Use `--parents`, `--subtree`
or `--all` to include ancestors, descendants or the whole stack.
Single-PR operations work without stack support. Checkout also supports
closed PRs, forks and `--for-write`.

`tod pr rebase` can publish immediately. Preview with `--dry-run`. If a
conflict pauses the rebase, edit the listed files and run
`tod pr rebase --continue` to submit or `tod pr rebase --abort` to cancel
offline. Check the results even on failure. Earlier updates can have succeeded.
Add `--json` to any of these four commands for scripts.
See the [CLI reference](cli.md#stacked-pull-requests) for scopes and recovery.

**Upgrade note** — Finish or abort a paused local stack rebase with your
older version of tod before upgrading. The new commands use OneDev's
stacked PR API and leave legacy local stack data untouched.

## Installation

### macOS, Linux, and FreeBSD

```bash
curl -fsSL 'https://code.onedev.io/onedev/tod/~raw?revision=main&file=install.sh' | bash
```

The script detects your platform and architecture, downloads the matching
binary, and installs it to a directory on your `PATH` (overwriting an existing
`tod` if one is already installed). To choose a different location, set
`INSTALL_DIR`:

```bash
curl -fsSL 'https://code.onedev.io/onedev/tod/~raw?revision=main&file=install.sh' | INSTALL_DIR="$HOME/bin" bash
```

### Windows

```powershell
irm 'https://code.onedev.io/onedev/tod/~raw?revision=main&file=install.ps1' | iex
```

The script downloads `tod.exe` for your architecture and installs it to a
directory on your `PATH` (overwriting an existing install if found). To choose
a different location:

```powershell
$env:INSTALL_DIR = "$HOME\bin"; irm 'https://code.onedev.io/onedev/tod/~raw?revision=main&file=install.ps1' | iex
```

### Build from source

**Requirements:** Go 1.22.1 or higher.

```bash
git clone https://code.onedev.io/onedev/tod.git
cd tod
go build
```

## Configuration

Run `tod config set` to create or update the config file interactively. Each
property is prompted for in turn — the current server URL is shown in
`[brackets]` as a default (press Enter to keep it, or type a new value to
replace it), and the access-token prompt is always blank (press Enter to
keep the existing token, or type a new one to replace it):

```bash
tod config set
# OneDev server URL [https://onedev.example.com]: ...
# OneDev personal access token (press Enter to keep existing): ...
```

For scripts and other non-interactive setups, pass the property name and
value positionally to update one property at a time without prompts:

```bash
tod config set server-url https://onedev.example.com
tod config set access-token your-personal-access-token
tod config set trust-certs-file /path/to/trust-certs.pem
```

`tod config get` prints the active configuration (with the token redacted)
and `tod config get <property name>` prints a single property. Property
names are `server-url`, `access-token`, and `trust-certs-file`.
`tod config path` prints the path being used.

Set `trust-certs-file` when the OneDev server uses a self-signed certificate
or a CA root not trusted by your system. The file should contain one or more
Base64 encoded PEM certificates, beginning with
`-----BEGIN CERTIFICATE-----` and ending with `-----END CERTIFICATE-----`.

The config file is searched at the following locations (first match wins):

1. `$XDG_CONFIG_HOME/tod/config`
2. `~/.config/tod/config`

It uses INI format and is written with mode `0600`:

```ini
server-url=https://onedev.example.com
access-token=your-personal-access-token
trust-certs-file=/path/to/trust-certs.pem
```

The `ONEDEV_SERVER_URL`, `ONEDEV_ACCESS_TOKEN`, and
`ONEDEV_TRUST_CERTS_FILE` environment variables override their corresponding
config-file properties.

## Quick start

```bash
# Run CI job against your uncommitted changes
cd /path/to/onedev-git-repository
tod build run --local ci

# Run ci job against the main branch
tod build run --branch main ci

# Check out pull request PROJ-123 into the current working directory
tod pr checkout PROJ-123

# Check out the issue branch, starting it from release/2.x if it doesn't exist
tod issue checkout PROJ-456 --for-write --from release/2.x

# Query open issues assigned to you
tod issue list --query 'assignee is me and state is "Open"'

# Inspect the most recent failing build for a project
tod build list --query 'not(successful)' --count 1
tod build get <ref>
tod build get-log <ref>
```

API commands also work outside a local checkout. Use qualified references for
existing entities and explicit projects when creating issues, pull requests,
or builds:

```bash
tod issue get 'myproject#123'
tod issue create 'Fix login' --project myproject
tod issue create-branch 'myproject#123' --from release/2.x
tod pr create 'Fix login' --source-project myproject --source-branch issue-123
tod build run ci --project myproject --branch main
```

Issue, pull request, and build lists query all accessible projects when neither
`--project` nor a current project inferred from the working directory is
available.

Both `tod issue checkout` and `tod issue create-branch` accept `--from` with
a branch, tag, or commit. Omit it to use the issue's commit, build, or
project default branch. Both commands reuse an existing issue branch unchanged.

Checkout commands also move already retrieved submodules to the commits
recorded by the checked out revision, fetching from the remote of the submodule
when a commit is missing locally. Submodules that have not been retrieved stay
untouched; retrieve them with `git submodule update --init <path>` when needed.

## Scripting

Entity queries and operations that return an identity already produce JSON.
You can pass `--json` explicitly, as in `tod pr get 102 --json`. Use the same
flag for structured results from `pr stack`, `pr checkout`, `pr sync`,
`pr rebase`, `issue checkout`, `build run` and `build check-spec`.

```bash
tod build run ci --branch main --json > build.json 2> build.log
```

The JSON file contains the build identity and final status. Live logs and
progress go to stderr. Diffs, logs fetched with `build get-log`, and
downloaded files keep their native formats. See the
[CLI reference](cli.md#output-formats) for the full output rules.

## Agent skills

TOD ships ten tool-agnostic `SKILL.md` files under [`skills/`](skills/) that
teach AI agents how to drive common OneDev workflows through the CLI:

- `using-tod` — work with OneDev entities and server-backed PR stacks
- `edit-build-spec` — author and validate `.onedev-buildspec.yml`
- `fix-failed-build` — fix a failed build from a prompt-provided build
  reference
- `generate-commit-message` — compose a message that satisfies OneDev
  requirements
- `work-on-issue` — check out and implement issue work
- `submit-issue-work` — submit issue code changes and/or saved comments,
  updating or creating a pull request when submitting code
- `work-on-code-comment` — investigate a standalone code comment and prepare a reply or fix
- `submit-code-comment-work` — post replies and publish requested changes or PRs
- `work-on-pull-request` — review a pull request or implement follow-up work
- `submit-pull-request-work` — submit code changes and/or saved discussion,
  review, and merge actions for an existing pull request

See [skills/README.md](skills/README.md) for how to install these into Claude
Code, Codex, Cursor, or any other agent that reads `SKILL.md` files.

## Notes for local CI runs

### Nginx configuration

If OneDev is running behind Nginx, disable HTTP buffering for log streaming:

```nginx
location /~api/streaming {
    proxy_pass http://localhost:6610/~api/streaming;
    proxy_buffering off;
}
```

See the [OneDev Nginx setup documentation](https://docs.onedev.io/administration-guide/reverse-proxy-setup#nginx)
for details.

### Security considerations

If the job accesses job secrets, make sure the authorization field is cleared
to allow all jobs. Setting authorization to allow all branches is not
sufficient — local changes are pushed to a temporal ref that does not belong
to any branch.

When initialized submodules contain local changes, `tod build run --local`
collects and sends their snapshots recursively before sending the parent
repository. A submodule that needs to be sent must point to a project on the
configured OneDev server, and the access token must have permission to push to
that project. When the command is started anywhere inside a submodule, it uses
the outermost superproject as its working directory by default. Pass
`--working-dir` explicitly to run against the submodule itself.

### Performance tips

1. **Large repositories** — use an appropriate clone depth in checkout steps
   instead of full history.
2. **External dependencies** — use
   [caching](https://docs.onedev.io/tutorials/cicd/job-cache) for downloads
   and intermediate files.
3. **Build optimization** — cache slow-to-generate intermediate files.

## Contributing

TOD is part of the OneDev ecosystem. For contributions, issues, and feature
requests, visit the [OneDev project](https://code.onedev.io/onedev/tod).

## License

See [license.txt](license.txt).
