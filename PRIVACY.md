# Privacy Policy

- **Effective Date:** January 1, 2027
- **Applies to:** MTE (Mini Text Editor) (pre beta) desktop application (`Little-Data/Mte-aggressive-beta`)

MTE (pre beta) is a local-first, open-source native code editor. We do not collect telemetry, analytics, crash reports, or personal data, and we do not operate backend servers that receive your source code, files, or activity.

MTE (pre beta) is an unofficial modified version of MTE `Open-Mte/Mte`, and the two may differ in features.

All references to `MTE` below refer to `MTE (pre beta)` and do not represent the official MTE `Open-Mte/Mte`.

中文版本的隐私政策可在 [PRIVACY.zh-CN.md](PRIVACY.zh-CN.md) 查看。

---

## 1. Data We Do Not Collect

MTE does **not**:

- Require user accounts, sign-in, or cloud synchronization.
- Collect usage analytics, behavioral telemetry, or diagnostic crash reports.
- Track, inspect, or upload the files, workspaces, terminal sessions, or Git repositories you open.
- Sell, rent, or share personal information with third parties.

---

## 2. Data Stored Locally on Your Device

To provide standard code editor features, MTE stores application state locally on your device. This data never leaves your machine unless you explicitly copy, back up, or sync those directories yourself.

### Storage Locations

- **Application configuration directory:**
  - Windows: `%AppData%\MTE(pre beta)`
  - macOS: `~/Library/Application Support/MTE(pre beta)`
  - Linux: `$XDG_CONFIG_HOME/MTE(pre beta)` (defaults to `~/.config/MTE(pre beta)`)
- **Optional per-workspace configuration:** `<workspace>/.mte/settings.json`
- **Temporary cache files:** OS user cache directory (used for short-lived helper files such as CLI wait handoffs)

### Categories of Local Data

- **Settings, Profiles, and Customization:** User and workspace preferences (`settings.json`), named profiles (`profiles.json`), custom keybindings (`keybindings.json`), snippets, custom language definitions, workspace trust choices (`workspace-trust.json`), LSP and formatter policies (`lsp-policy.json`, `format-policy.json`), and notification preferences (`notifications.json`).
- **Session State, Recent Workspaces, and Unsaved Drafts:** Open windows, tabs, split layouts (`workbench_layout.json`), recently opened folders and files (`history.json`), search history, Git timeline filter preferences, and unsaved buffer drafts used to restore your session after restarts or unexpected exits.
- **Local File History:** Automatic local snapshots of saved files stored under `<config-dir>/local-history` so you can compare revisions or recover deleted files. Retention limits and exclusions are configurable, and local history can be disabled via `workbench.localHistory.enabled`.

---

## 3. Git, SSH, and Credential Prompt Handling

MTE integrates with the locally installed `git` and `ssh` executables to display repository status, diffs, blame annotations, commit history, branches, and worktrees.

- **Integrated Askpass Prompts:** When MTE's integrated credential prompt setting is enabled, MTE intercepts `GIT_ASKPASS` and `SSH_ASKPASS` requests through a local loopback-only (`127.0.0.1`) ephemeral HTTP endpoint authenticated by a per-invocation random token.
- **No Credential Persistence by MTE:** HTTPS credentials, SSH key passphrases, and host key confirmations entered in MTE's prompt are passed directly to your local `git` or `ssh` process. MTE may hold entered credentials briefly in memory during a single composite action (such as Pull followed by Push during Sync), but **never writes your credentials to disk and never transmits them to MTE's developers**.
- **External Credential Helpers:** Any long-term credential caching is controlled solely by your Git configuration and operating system credential manager. You can disable MTE's integrated prompts in Settings at any time to defer exclusively to external credential helpers.

---

## 4. Network Requests

MTE is designed to work offline. Network connections are initiated only for specific features and connect directly to the relevant third-party or user-specified endpoints:

- **Application Updates:** When checking for or installing updates, MTE contacts GitHub Releases for `Little-Data/Mte-aggressive-beta` to retrieve release metadata and signed update packages.
- **Git Commit Author Avatars:** When viewing the Git Timeline, MTE may request commit author avatars from GitHub Avatars (`avatars.githubusercontent.com` / `github.com`) or Gravatar (`www.gravatar.com`, using the MD5 hash of the commit author's email address).
- **Markdown Remote Images:** When previewing a Markdown document that references external `http://` or `https://` image URLs, MTE fetches those images directly from the referenced hosts.
- **User-Initiated External Tools and Commands:** Remote Git operations (`fetch`, `pull`, `push`, `clone`), language server (LSP) or formatter installations, and commands you execute in the integrated terminal connect directly to the hosts configured by you or those tools.

Requests made to third-party services (such as GitHub, Gravatar, or remote image hosts) are subject to those services' own privacy policies.

---

## 5. Data Retention and Deletion

All data persisted by MTE resides on your local machine under your control:

- You can clear recent items, search history, and local file history, or disable optional features such as local file history and search history in Settings.
- You can remove all locally stored MTE application data at any time by deleting the MTE configuration directory (`%AppData%\MTE(pre beta)`, `~/Library/Application Support/MTE(pre beta)`, or `~/.config/MTE(pre beta)`) and any `<workspace>/.mte/` folders.

---

## 6. Changes and Contact

Because MTE is open source, every change to this Privacy Policy is publicly tracked in the repository history at <https://github.com/Little-Data/Mte-aggressive-beta>.

If you have questions or concerns about this Privacy Policy or MTE's data practices, please open an issue at:

- **GitHub Issues:** <https://github.com/Little-Data/Mte-aggressive-beta/issues>