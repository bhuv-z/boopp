# Packaging, release and backend research

Research for notifier v1 (plan steps S2, S5, S6, S9, S10). Every factual claim cites a primary source. Items marked **unverified** were not confirmed from a fetched primary source and must be checked before they are relied on. Sources are listed at the end.

Sources cited as `[n]` refer to the numbered list in the `Sources:` line.

---

## 1. Wheel tags for a bundled native binary

- **Tag format.** `{python tag}-{abi tag}-{platform tag}`. `py3` means a cross-version package; `none` ABI means no C extension. `py3-none-any` is wrong for a bundled binary: it would install the wrong executable on other platforms. Use `py3-none-<platform>`. [1]
- **Platform tag = sysconfig normalised.** Simple form is `sysconfig.get_platform()` with `-` and `.` replaced by `_`, e.g. `win_amd64`, `linux_x86_64`. [1]
- **Platform-specific wheels for non-extension binaries are allowed.** The spec says built distributions "may be platform specific ... such as by including a native executable invoked as a subprocess." [1]
- **Windows.** `win_amd64` and `win_arm64` follow the sysconfig rule above. [1] (Exact `win_arm64` acceptance on PyPI: **unverified**.)
- **macOS.** Schema `macosx_x_y_arch`. For macOS 11+, `macosx_11_0_arm64` style. macOS 11 was the first release supporting arm64. [1]
  - `universal2` (arm64 + x86_64 in one file) is a "fat" binary tag. [1] Per-arch tags are the more specific choice; installers try the most specific tag first. [1]
  - Go builds one `GOARCH` per invocation. Combining into universal2 needs an extra tool (`lipo`, not researched). **Unverified** whether Go's minimum macOS deployment target needs a value other than the one chosen; OPEN.
- **Linux.** Plain `linux_*` is the basic tag. [1] But PyPI rejects native `linux` tags unless auditwheel validated, per maturin: "Wheels with the native `linux` tag will be rejected by pypi." [2]
  - `manylinux_x_y_arch` (manylinux2014 = glibc 2.17, covers x86_64 and aarch64). [1]
  - `musllinux_x_y_arch` is for musl systems (e.g. Alpine). Installers on musl select musllinux tags. [1]
- **uv and ruff.** Both use maturin with `bindings = "bin"` (the Rust binary shipped as a wheel script). [3][4] Maturin picks the Linux tag: "The default is the lowest compatible manylinux tag, or plain linux if nothing matched." [2] Exact per-file tags on PyPI for uv/ruff: **unverified** (PyPI JSON too large to fetch here).

**Answer to "is manylinux needed for a static Go binary?"**
- Loading does not need it: a static binary has no glibc dependency. [inference; Go linking behaviour not fetched, **unverified**]
- PyPI needs a manylinux or musllinux tag, not plain `linux`. [2]
- Musl hosts only select musllinux tags. [1] So ship both families.

**Recommendation (S5):**
- Build one wheel per target: `py3-none-win_amd64`, `py3-none-win_arm64`, `py3-none-macosx_11_0_arm64`, `py3-none-macosx_10_12_x86_64` (macOS floor **OPEN**), `py3-none-manylinux_2_17_x86_64`, `py3-none-manylinux_2_17_aarch64`, `py3-none-musllinux_1_2_x86_64`, `py3-none-musllinux_1_2_aarch64` (musl floor **OPEN**).
- Do not use `py3-none-any` and do not use plain `linux_*`.
- Build wheels with a small CI script (per IMPLEMENTATION_NOTES). Wheel `WHEEL` and `RECORD` rules not checked here; verify against the binary wheel spec (**OPEN**, not fetched).

---

## 2. PyPI trusted publishing (OIDC)

- **What it is.** Trusted Publishing uses OpenID Connect. A CI provider (GitHub Actions) issues a short-lived OIDC token. PyPI verifies the token signature and matches its claims against a publisher configured on PyPI. Matching gives a 15-minute PyPI API token. No stored API token. [5][6]
- **OIDC provider.** GitHub's issuer is `https://token.actions.githubusercontent.com`. Token claims include `repository`, `ref`, `job_workflow_ref`, `environment`, `sub`. [7]
- **Caveat on `sub`.** Repos created after July 15, 2026 use an immutable `sub` format with owner and repo IDs. [7] Whether PyPI matches that format: **unverified**.
- **Publisher config on PyPI.** For GitHub you give: repository owner, repository name, workflow filename (e.g. `release.yml`), and optionally a GitHub environment name. [8]
- **Pending publisher (first release).** Register on the account "Publishing" page with the project name. It converts to a normal publisher on first use. It does not reserve the name until used; if another user registers the name first, the pending publisher is invalidated. [9]
- **Multiple publishers.** A project can have several publishers; a publisher can serve several projects. [6]
- **Account-resurrection check.** PyPI also checks `repository_owner_id`. [6]
- **Workflow requirements.**
  - Job needs `permissions: id-token: write`; no username or password. [10]
  - Environment is optional but "strongly recommended": it allows required reviewers. [8][10]
  - Trusted publishing is not supported from a reusable workflow; put the publish job in a non-reusable workflow. [10]
  - Keep `id-token: write` only on the publish job, not globally. [10]
- **Tooling.**
  - `pypa/gh-action-pypi-publish` is Docker-based: Linux jobs only. It also generates PEP 740 attestations by default under trusted publishing. [10]
  - `uv publish --trusted-publishing always` is the command maturin's generator uses; no `UV_PUBLISH_TOKEN`. [2]

**Recommendation (S6):**
- Release workflow `release.yml` with a publish job only:
  - Top-level `permissions: contents: read`.
  - Publish job: `permissions: id-token: write` and `environment: pypi` (create the GitHub environment; add required reviewers).
  - Build job separate, uploads `dist/` as an artifact; publish job downloads it.
- Register the PyPI pending publisher with owner, repo, `release.yml`, environment `pypi` before the first tag.
- Choose either `pypa/gh-action-pypi-publish` (Linux only, fine) or `uv publish --trusted-publishing always`. Do not use API tokens.
- Do not run PyPI publishing from a reusable workflow.

---

## 3. Artifact provenance (GitHub attestations)

- **What it produces.** `actions/attest` (v4 at time of writing) creates signed SLSA build-provenance attestations for subjects. Signing uses a short-lived Sigstore certificate tied to the workflow's OIDC identity. Public repos use the public-good Sigstore instance and a public transparency log; private repos use GitHub's Sigstore instance. The bundle is written as a Sigstore bundle JSON file and exposed as the `bundle-path` output. [11][12]
- **`attest-build-provenance`.** Now a wrapper around `actions/attest`; new code should use `actions/attest`. [13]
- **Permissions.**
  - Docs (binaries): `id-token: write`, `contents: read`, `attestations: write`. [12]
  - README (`actions/attest`): lists `id-token`, `attestations`, and `artifact-metadata: write`; says `artifact-metadata` is needed "to create the artifact storage record". [11]
  - **Disagreement:** README lists `artifact-metadata: write` as a general requirement; GitHub's binary example omits it. Storage records are only created when `push-to-registry` is true and `artifact-metadata: write` is set [12]. Resolution: `artifact-metadata: write` is not needed for binaries.
- **Subjects.** `subject-path` takes globs and lists, up to 1024 subjects. A `subject-checksums` file (shasum format) is also accepted. [11]
- **Verifier command (consumer).** [12][14]
  ```
  gh attestation verify PATH/TO/YOUR/BUILD/ARTIFACT-BINARY -R OWNER/REPO
  ```
  - `-R OWNER/REPO` names the repo whose workflow built the artifact.
  - Verification of other predicate types needs `--predicate-type`; not needed here.
  - Extra policy flags (e.g. signer workflow, cert identity): **unverified** (gh manual fetch truncated).
- **Scope.** Attestations link an artifact to source and build instructions. They do not prove the artifact is safe. [15]

**Recommendation (S6):**
- Build job: `permissions: contents: read, id-token: write, attestations: write`.
- After building each per-platform binary, run `actions/attest@v4` with `subject-path` = the binary files (and the wheels if desired).
- Upload the binaries to GitHub Releases. Document the exact `gh attestation verify ... -R OWNER/REPO` command in the README for consumers.
- Wheel-level provenance on PyPI is separate (PEP 740, via pypa action default). [10]

---

## 4. Go process-tree kill and pipe-holding descendants (S2)

**Go `os/exec` facts.**
- `Cmd.WaitDelay`: if non-zero it bounds two things in `Wait`: (a) a child that does not exit after its context is cancelled, and (b) a child that exits but leaves I/O pipes open. When the delay expires the child is killed (`os.Process.Kill`) and then pipes are closed. If the child exited successfully, `Wait` returns `ErrWaitDelay`. If zero, pipes are read to EOF, which may wait for orphaned descendants. [16]
- `CommandContext` sets `Cancel` to call `Kill` on the process, and leaves `WaitDelay` unset. [16] `Kill` targets the leader process only (inferred from the `Cancel` doc; `os.Process.Kill` doc not fetched).
- `Wait` waits for copying goroutines on non-`*os.File` stdout/stderr. [16]

**The orphan problem.**
- golang/go#23019: if C1 starts C2, C2 inherits the pipes, and C1 exits, `Wait` blocks until C2 closes the pipes. The issue was closed as not planned; Go's answer is `WaitDelay`. [17]
- Killing only C1 therefore does not free `Wait`. C2 keeps running with the pipe open.

**Linux/macOS.**
- `SysProcAttr.Setpgid` puts the child in its own process group (`syscall` package). [18]
- Community pattern from #23019: `Setpgid: true`, then `syscall.Kill(-pid, SIGKILL)` on cancel. [17] (Not an authoritative Go doc; the pattern is standard POSIX.)
- Descendants that call `setsid` or change group leave the group and are not killed by `-pgid`. `WaitDelay` still bounds the wait.

**Windows.**
- Job objects: `CreateJobObject`, `AssignProcessToJobObject`, `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` (closing the last handle kills all job processes). [19]
- Job-object breakaway: `CREATE_BREAKAWAY_FROM_JOB` only has effect if the job allows breakaway. Do not set it for our child. [19][20]
- `CREATE_NEW_PROCESS_GROUP` only disables Ctrl+C for the group and is for `GenerateConsoleCtrlEvent`; it does not kill descendants. [20]
- Go `os/exec` exposes no job-object API. The stdlib `syscall` package on Windows: whether `CreateJobObject` is exported there (vs `golang.org/x/sys/windows`) is **unverified** (fetched `syscall` docs were the Linux render). A `syscall.NewLazyDLL("kernel32.dll")` call would stay stdlib-only: **unverified**.
- `taskkill /T /F /PID <pid>` ends the process and its child processes. [21] Children whose parent already exited are not reached (inference from "child processes started by it").

**Recommendation (S2):**
- Unix: `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`; on timeout, `syscall.Kill(-pid, syscall.SIGKILL)`.
- All platforms: set `cmd.WaitDelay` (about 200 ms) and a 2 s context. Budget: 2 s deadline plus `WaitDelay` stays under 2.2 s; the output read is then bounded.
- Windows: start with `taskkill /T /F`. Evaluate a job object via `syscall.NewLazyDLL` only if the test shows orphans; do not add `golang.org/x/sys` without approval (AGENTS rule).
- Do not add `CREATE_BREAKAWAY_FROM_JOB` or `CREATE_NEW_PROCESS_GROUP`.
- Use `//go:build` constraints, not `_unix`/`_windows` file suffixes (AGENTS rule: no `_windows`, `_darwin`, `_linux` suffixes).
- Test: child that spawns `sleep 30` holding stdout; expect return ≤ 2.2 s and no orphan.

---

## 5. notify-send (Linux)

**Exit codes (from source, libnotify master).** [22]
- `0`: notification shown, or `--version`, `--help`.
- `1` for every error path: option parse error (`exit (1)`), no summary, invalid UTF-8 in summary or body, invalid hint syntax, `notify_init` failure, `notify_notification_show` failure ("Failed to show notification: ..."), action unsupported (`show_error`).
- Missing binary: Go returns `exec.ErrNotFound` from `LookPath`. [23]
- Exit `1` does not separate "no notification service" from other errors. Both come out as `Failed to show notification`. stderr text parsing is fragile.

**Syntax.** [22][24]
- `-a, --app-name=APP_NAME` (man page). Source uses GOption and accepts `--app-name=VALUE`. [22][24]
- `--`: GOption end-of-options sentinel (standard GLib behaviour). Verified in code? The source uses `g_option_context_parse` (GOption) but the GLib doc was not fetched. **Unverified**; test it.
- Positional: `SUMMARY [BODY]`. A summary starting with `-` needs `--` to avoid option parsing.

**Body processing (source).** The body is passed through `g_strcompress` before use, so backslash sequences are interpreted; the summary is not. [22] Consequence: a user backslash in body is altered. Escape `\` as `\\` before passing (so g_strcompress restores it) — derived from source, needs a test.

**Markup.** The spec allows simple markup in the body; escape `<`, `>`, `&`. [25]

**Session bus.** Notification server is a session-scoped D-Bus service `org.freedesktop.Notifications` on the session bus. It "can optionally be activated automatically" and "clients must not assume that it is available." [25] The session-bus env var (`DBUS_SESSION_BUS_ADDRESS`) is not named in the fetched spec text; **unverified** as a check.

**Recommendation (S9):**
- Run `notify-send --app-name=boopp -- SUMMARY BODY` via argv (no shell).
- Missing binary (`exec.ErrNotFound`) → `unsupported`.
- Session bus unavailable → `unsupported`. Detection: check `DBUS_SESSION_BUS_ADDRESS` (**unverified** as sufficient; OPEN).
- Exit 1 → `failed` with stderr text. Do not claim `unsupported` from exit 1 alone.
- Escape body backslashes and `<>&`; always pass `--` before user text.
- Open: verify on a real Linux desktop without a notification daemon what stderr and exit code appear.

---

## 6. osascript and `display notification` (macOS)

**`display notification` syntax.** `display notification text [with title text] [subtitle text] [sound name text]`. "Exactly how the notification is presented is controlled by the 'Notifications' preferences ... users may ... not display them at all." [26] So `shown` means the request was accepted, not seen.

**argv to `on run argv`.** [27]
- "Any arguments following the script will be passed as a list of strings to the direct parameter of the 'run' handler." Example: `osascript a.scpt world` → `on run argv` gets `{"world"}`. [27]
- Script from stdin requires `-` as the script-name placeholder: "to pass arguments to a STDIN-read script, you must explicitly specify '-' for the script name." [27]
- `-e` given: "osascript will not look for a filename in the argument list." [27] Whether args after `-e` reach `argv` is not stated. **Unverified**.
- Apple's own handler page (`ASLR_handlers`) returned 404 and was not checked; the `on run argv` syntax above comes from the man page only.

**Leading `-` in user text.** The man page does not say how osascript's own option parser treats an argument like `-x` or `--` after the script-name slot. **Unverified**. The `-` placeholder is documented; the dummy-argument trick in IMPLEMENTATION_NOTES is a reasonable guess, not a documented guarantee.

**Alternative that avoids argv parsing.** AppleScript `system attribute` "Gets environment variables" [26]. Pass title and message as environment variables (`env` for the child process) and read them with `system attribute "BOOPP_TITLE"`. Still data, not script text. Size limits: **unverified**.

**Recommendation (S9):**
- Script fixed text, delivered via stdin with `-` placeholder, e.g. `osascript -l AppleScript - <title> <message>`, script `on run argv`, call `display notification (item 2 of argv) with title (item 1 of argv)`.
- Add CI tests (macOS runner) with title/message beginning with `-`, `--`, and quotes. If argv is mangled, switch to environment variables via `system attribute`.
- `osascript` exit 0 does not prove permission: macOS permission belongs to the sender. Report `shown` as "accepted" and document the limit (IMPLEMENTATION_NOTES agrees).

---

## 7. Workflow validation: actionlint and action pinning

**actionlint checks.** Syntax; `${{ }}` expression types; action inputs and outputs; reusable-workflow inputs; shellcheck and pyflakes for `run:` (integration: whether shellcheck must be installed is **unverified**); script injection from untrusted inputs; hard-coded credentials; runner labels; glob syntax; `needs:` dependencies; cron syntax. [28]

**Install options.** Binary release, Homebrew, `go install`, Docker. [28] README's `go install` form uses `@latest`. [28]

**Pinning actionlint.**
- Version referenced in README docs: v1.7.12. [28] Verify the latest tag before pinning.
- Form: `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12`. The `go run pkg@version` form and its checksum behaviour were **not** verified against the Go modules reference (fetch truncated).

**Why SHA-pin actions.** A full-length commit SHA means a backdoor would need a SHA-1 collision; tags can be moved or deleted. [29] Verify the SHA comes from the action's repo, not a fork. [29] Repos with workflow dependency lockfiles get stronger protection and supersede SHA pinning. [29] Dependabot version updates work with SHA pins that have a tag comment. [29] Dependabot alerts do not fire for SHA pins. [29]

**Least privilege for workflows.** Default `GITHUB_TOKEN` to read; raise per job. [29] Avoid `pull_request_target` with untrusted checkout. [29]

**Recommendation (S10):**
- Run actionlint in CI via `go run github.com/rhysd/actionlint/cmd/actionlint@<pinned tag>` (pinned, not `@latest`).
- Pin every third-party action to a full SHA with a `# vX.Y.Z` comment; `actions/*` included.
- Top-level `permissions: contents: read`; elevate per job only where needed (`id-token: write` and `attestations: write` on the release build/publish jobs).
- Add a semgrep pass per AGENTS.md on changed files.

---

## Disagreements found

| Topic | Source A | Source B | Resolution |
|---|---|---|---|
| Platform tags for Linux | Packaging spec: `linux_x86_64` is a valid simple platform tag [1] | maturin: PyPI rejects native `linux` tags [2] | Use manylinux/musllinux tags for PyPI |
| attest permissions | actions/attest README includes `artifact-metadata: write` [11] | GitHub binary example omits it [12] | Omit for binaries; needed only for storage records |
| notify-send `-A` index base | man page: starts at 1 [22] | source help string: starts at 0 [22] | Code behaviour is 1-based (`i` incremented before use); do not depend on either |

## Could not answer authoritatively

- Exact tags shipped by uv and ruff on PyPI (JSON too large to fetch). [3][4]
- `gh attestation verify` policy flags beyond `-R` (gh manual truncated). [14]
- Apple's `on run argv` handler page and leading-`-` behaviour in osascript (404; man page silent). [27]
- notify-send `--` handling via GOption (GLib doc not fetched) and stderr text when no notification service runs. [22]
- Stdlib-only Windows job-object access (`syscall` Windows docs not fetched). [18]
- Minimum macOS / musl versions for the wheel tags. [1]
- `go run pkg@version` behaviour. [28]
- Wheel `WHEEL`/`RECORD` details (binary wheel spec not fetched).

---

Sources:
[1] https://packaging.python.org/en/latest/specifications/platform-compatibility-tags/
[2] https://www.maturin.rs/distribution.html
[3] https://raw.githubusercontent.com/astral-sh/ruff/main/pyproject.toml
[4] https://raw.githubusercontent.com/astral-sh/uv/main/pyproject.toml
[5] https://docs.pypi.org/trusted-publishers/
[6] https://docs.pypi.org/trusted-publishers/internals/
[7] https://docs.github.com/en/actions/concepts/security/openid-connect
[8] https://docs.pypi.org/trusted-publishers/adding-a-publisher/
[9] https://docs.pypi.org/trusted-publishers/creating-a-project-through-oidc/
[10] https://github.com/pypa/gh-action-pypi-publish
[11] https://github.com/actions/attest
[12] https://docs.github.com/en/actions/security-guides/using-artifact-attestations-to-establish-provenance-for-builds
[13] https://github.com/actions/attest-build-provenance
[14] https://cli.github.com/manual/gh_attestation_verify
[15] https://docs.github.com/en/actions/concepts/security/artifact-attestations
[16] https://pkg.go.dev/os/exec
[17] https://github.com/golang/go/issues/23019
[18] https://pkg.go.dev/syscall
[19] https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects
[20] https://learn.microsoft.com/en-us/windows/win32/procthread/process-creation-flags
[21] https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/taskkill
[22] https://github.com/GNOME/libnotify/blob/master/tools/notify-send.c
[23] https://pkg.go.dev/os/exec (ErrNotFound)
[24] https://man.archlinux.org/man/notify-send.1
[25] https://specifications.freedesktop.org/notification-spec/latest/basic-design.html
[26] https://developer.apple.com/library/archive/documentation/AppleScript/Conceptual/AppleScriptLangGuide/reference/ASLR_cmds.html
[27] https://keith.github.io/xcode-man-pages/osascript.1.html
[28] https://github.com/rhysd/actionlint
[29] https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions

Sources:
https://packaging.python.org/en/latest/specifications/platform-compatibility-tags/ · https://www.maturin.rs/distribution.html · https://raw.githubusercontent.com/astral-sh/ruff/main/pyproject.toml · https://raw.githubusercontent.com/astral-sh/uv/main/pyproject.toml · https://docs.pypi.org/trusted-publishers/ · https://docs.pypi.org/trusted-publishers/internals/ · https://docs.github.com/en/actions/concepts/security/openid-connect · https://docs.pypi.org/trusted-publishers/adding-a-publisher/ · https://docs.pypi.org/trusted-publishers/creating-a-project-through-oidc/ · https://github.com/pypa/gh-action-pypi-publish · https://github.com/actions/attest · https://github.com/actions/attest-build-provenance · https://docs.github.com/en/actions/security-guides/using-artifact-attestations-to-establish-provenance-for-builds · https://docs.github.com/en/actions/concepts/security/artifact-attestations · https://cli.github.com/manual/gh_attestation_verify · https://pkg.go.dev/os/exec · https://github.com/golang/go/issues/23019 · https://pkg.go.dev/syscall · https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects · https://learn.microsoft.com/en-us/windows/win32/procthread/process-creation-flags · https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/taskkill · https://github.com/GNOME/libnotify/blob/master/tools/notify-send.c · https://man.archlinux.org/man/notify-send.1 · https://specifications.freedesktop.org/notification-spec/latest/basic-design.html · https://developer.apple.com/library/archive/documentation/AppleScript/Conceptual/AppleScriptLangGuide/reference/ASLR_cmds.html · https://keith.github.io/xcode-man-pages/osascript.1.html · https://github.com/rhysd/actionlint · https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions
