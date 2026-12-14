<h1 align="center">Taskmer</h1>

<p align="center">
  Run long tasks from your terminal. Describe them in a <code>.json</code> file, watch every step live,<br>
  and take over the keyboard whenever you need to.
</p>

<p align="center">
  <a href="https://github.com/sudo-joaopuser/taskmer/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/sudo-joaopuser/taskmer?style=flat-square&color=444"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/sudo-joaopuser/taskmer?style=flat-square&color=444"></a>
  <img alt="Linux, amd64 and arm64" src="https://img.shields.io/badge/linux-amd64%20%7C%20arm64-444?style=flat-square">
  <img alt="Written in Go" src="https://img.shields.io/github/go-mod/go-version/sudo-joaopuser/taskmer?style=flat-square&color=444">
</p>

<p align="center">
  <img src="assets/run.svg" alt="Deploying a website: following the steps, leaving and coming back, reviewing the build and answering a password" width="900">
</p>

<p align="center"><sub>Deploying a pretend website with <a href="examples/deploy-website.json">examples/deploy-website.json</a></sub></p>

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/sudo-joaopuser/taskmer/main/install.sh | bash
```

It downloads a single program, checks its checksum and puts it in `~/.local/bin`. No `sudo`, nothing else to install.
Run it again to update. You need Linux (or WSL) and `bash`. The editor uses `vim` and importing from Git uses `git`.

Then try the deploy from the video. Nothing real happens, and any password will do:

```bash
taskmer import https://raw.githubusercontent.com/sudo-joaopuser/taskmer/main/examples/deploy-website.json
taskmer run deploy-website --set TARGET=production
```

## Why

- **It survives.** Tasks run in the background. Close the terminal or lose the SSH connection, and come back later with
  `taskmer attach`.
- **You see what matters.** Steps, time and progress on one side, the real output on the other. Programs that draw on the
  screen, such as the Android build, look the way they do in a normal terminal.
- **You stay in control.** Stop a step, open a terminal next to it, or answer a password. When a step asks for something,
  Taskmer takes you to it.
- **It is just a file.** A task is a folder with a `task-init.json` and your scripts. Keep it in Git and import it anywhere.

## Quick start

```bash
taskmer
```

| Menu | What it does |
| --- | --- |
| **Start one Task** | Choose a task, set its options and run it. `e` opens the editor |
| **Import from a URL** | Get a task from a Git repository or a `.json` file |
| **Create a New Task** | Give it a name, choose a template and edit it |

The editor is your own Vim, with the files of the task on the side. Every time you save, `task-init.json` and your `.sh`
scripts are checked, and a mistake shows up with its line. `F3` previews the screen without running anything.

## Example: an installer for Fastfetch

From an empty task to [Fastfetch](https://github.com/fastfetch-cli/fastfetch) running, in under a minute:

<p align="center">
  <img src="assets/fastfetch.svg" alt="Writing a task that installs Fastfetch, and running it" width="900">
</p>

The script does the work, in `scripts/install.sh`:

```bash
#!/usr/bin/env bash
# Installs the latest Fastfetch for the current user, without sudo.
set -euo pipefail

case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=aarch64 ;;
  *) echo "no build for $(uname -m)"; exit 1 ;;
esac
name=fastfetch-linux-$arch
url=https://github.com/fastfetch-cli/fastfetch/releases/latest/download/$name.tar.gz

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $name"
curl -fL --progress-bar -o "$tmp/fastfetch.tar.gz" "$url"
tar -xzf "$tmp/fastfetch.tar.gz" -C "$tmp"
install -Dm755 "$tmp/$name/usr/bin/fastfetch" ~/.local/bin/fastfetch
echo "Installed in ~/.local/bin/fastfetch"
```

And `task-init.json` says when to run it, and where to find the progress:

```json
{
  "version": 1,
  "name": "fastfetch",
  "description": "Installs Fastfetch for your user and shows it",
  "steps": [
    {
      "name": "Install",
      "description": "Downloads the latest release",
      "run": "./scripts/install.sh",
      "progress": "(\\d+)\\.\\d%"
    },
    { "name": "Check", "run": "~/.local/bin/fastfetch --version" },
    { "name": "Show", "description": "Your system at a glance", "run": "~/.local/bin/fastfetch --logo small" }
  ]
}
```

It is in [examples/fastfetch](examples/fastfetch). To get it, script included, and run it:

```bash
taskmer import https://github.com/sudo-joaopuser/taskmer/tree/main/examples/fastfetch
taskmer run fastfetch
```

## Writing a task

The deploy from the video, with real commands:

```json
{
  "version": 1,
  "name": "deploy-website",
  "cwd": "~/sites/blog",
  "env": { "NODE_ENV": "production" },
  "inputs": [
    { "id": "TARGET", "label": "Deploy to", "type": "select", "options": ["staging", "production"] },
    { "id": "BACKUP", "label": "Back up first", "type": "toggle", "default": true }
  ],
  "steps": [
    { "name": "Test", "description": "Nothing goes out if a test fails", "run": "npm test" },
    { "name": "Build", "run": "npm run build", "weight": 3 },
    { "name": "Backup", "run": "\"$TASKMER_PROJECT/scripts/backup.sh\"", "when": "BACKUP" },
    {
      "name": "Review",
      "when": "TARGET=production",
      "control": "The build is ready. Look at it, then go on."
    },
    {
      "name": "Upload",
      "run": "rsync -az --info=progress2 dist/ \"deploy@$TARGET.example.com:/srv/blog/\"",
      "progress": "(\\d+)%"
    },
    { "name": "Health check", "run": "curl -fsS \"https://$TARGET.example.com/\" > /dev/null && echo up" }
  ]
}
```

Only `version`, `name` and `steps` are required.

| Field | Meaning |
| --- | --- |
| `cwd` | Folder where the steps run. Accepts `~` and variables. Default: the folder of the task |
| `env` | Variables for the steps. They can use others: `"PATH": "$HOME/bin:$PATH"`. Write `$$` for a plain `$` |
| `inputs` | Options asked before starting. Each one becomes a variable named after its `id` |
| `steps` | What runs, in order. If one fails, the task ends, unless it has `retry` |
| `retry` | `true` is the same as `retry` in every step |
| `ui` | The screen, if you want your own. [See below](#designing-the-screen) |

**Inputs** are `text`, `select` (one of `options`) or `toggle` (`true` or `false`).

**Steps** accept:

| Field | Meaning |
| --- | --- |
| `name`, `run` | Name and command. Required |
| `description` | A line about the step, shown while it runs |
| `when` | Runs only if `"BACKUP"`, `"!BACKUP"` or `"TARGET=production"` |
| `progress` | Regular expression that finds the percentage in the output, inside parentheses |
| `weight` | How much the step counts in the overall progress. Default: 1 |
| `control` | Gives you the terminal when the step ends: `true`, or a text saying what to do. A step can have only this |
| `ask` | A question with a menu, shown before the step runs. [See below](#asking-before-a-step) |
| `retry` | `true`: if the step fails, the task waits with a terminal, so that you can fix it and run the step again |
| `cwd`, `env` | Same as above, for this step only |

### Asking before a step

```json
{
  "name": "Build",
  "ask": {
    "id": "MODE",
    "text": "Clean before building?",
    "warning": "A clean build takes much longer.",
    "options": ["Just build", "Clean and build"]
  },
  "run": "./build.sh \"$MODE\""
}
```

The task waits for the choice, and the step gets the chosen option in `$MODE`. `warning` is optional. If the step runs again,
it asks again. For what can be decided before starting, use `inputs`.

Good to know:

- Each step is a new `bash`, so `export` and `cd` do not reach the next one. Use `env` and `cwd`.
- A step fails when its **last** command fails. Join commands with `&&`, or use a script with `set -e`.
- Programs left behind with `&` may end with the step. Use `setsid` or `nohup` to keep them.
- `$TASKMER_PROJECT` is the folder of the task, `$TASKMER_RUN` the folder of this run and `$TASKMER_STEP` the step name.

## Taking control

Press `t` while a task runs:

| Option | What happens |
| --- | --- |
| **Go to the terminal of the step** | The very terminal where it is running. What you type goes to it, and `Ctrl+C` stops it |
| **Open another terminal** | A new one in the folder of the task, while the step keeps running. `Ctrl+T` switches between the two |
| **Stop this task** | Stops the step now and gives you a terminal |
| **Wait finish** | Lets the step end and gives you a terminal before the next one |

After the last two, `Ctrl+T` shows how to go on: continue, run the step again or cancel.

**Passwords and questions.** When a step asks for something (`sudo`, an SSH key, `[y/N]`, `menuconfig`), the screen goes to
its terminal by itself and comes back after you answer. Taskmer does not save what you type. If nobody is there, the task
waits and shows `needs you` in the menu and in `taskmer ps`.

`q` leaves the screen and the task goes on. `c` cancels it.

## Importing from Git

Paste any of these in **Import from a URL**, or pass it to `taskmer import`:

- a repository: `https://github.com/user/repo`, GitLab, Codeberg, Bitbucket or your own server
- a folder in it: `https://github.com/user/repo/tree/main/tasks/backup`
- a private one, with your SSH key: `git@github.com:user/repo.git`
- a `.json` file

Folders with a `task-init.json` come whole, with their scripts. Before saving, Taskmer shows every command and script, and
nothing from the repository runs on its own.

> [!WARNING]
> A task runs commands with your permissions. Read what you import. Taskmer makes hidden characters visible, but it cannot
> tell whether a command is dangerous.

## Commands

| Command | What it does |
| --- | --- |
| `taskmer` | Opens the menu |
| `taskmer run <task> [--set NAME=VALUE] [--detach]` | Starts a task with its default options |
| `taskmer attach [task]` | Goes back to a running task, or shows an old run |
| `taskmer ps [-a]` | Lists running tasks, or every run |
| `taskmer stop <task>` | Cancels a task and everything it started |
| `taskmer edit <task>` | Opens the editor |
| `taskmer import <address or file> [--task NAME] [--name NAME]` | Adds a task |
| `taskmer validate <task or file>` | Checks a task for errors |

## Designing the screen

Without `ui`, a task uses the screen you see above. To make your own, combine `rows` and `columns`:

```json
"ui": {
  "colors": { "accent": "#5f9ea0", "done": "green" },
  "layout": {
    "columns": [
      { "widget": "logs" },
      {
        "width": 36,
        "rows": [
          { "widget": "steps" },
          { "widget": "info", "height": 2, "items": { "Target": "$TARGET", "Time": "$elapsed" } },
          { "widget": "command", "title": "Server", "height": 3, "command": "ssh web uptime", "interval": 10 }
        ]
      }
    ]
  }
}
```

| Widget | Shows | Own fields |
| --- | --- | --- |
| `steps` | The steps: a list, or side by side when shorter than 6 lines | |
| `status` | Only the current step | |
| `progress` | The whole task in one line | |
| `logs` | The live output | |
| `info` | Names and values | `items` |
| `system` | Processor and memory in two lines | |
| `cpu`, `memory` | The same, with more detail | |
| `disk` | Disk space | `path` |
| `text` | A fixed text | `text` |
| `command` | The output of a command of yours, repeated | `command`, `interval` (seconds) |

- `width` and `height` are cells (`8`) or a percentage (`"70%"`). Without them, the parts share what is left.
- Titles, `items` and `text` accept your variables, plus `$elapsed`, `$step`, `$status`, `$percent`, `$task`, `$run` and
  `$host`.
- Colors: `accent`, `active`, `done`, `warn`, `error`, `pending`, `title`, `text`, `border` and `select`, with names like
  `green` or `#rrggbb`.

## Where things are

```
~/.taskmer/
  tasks/<name>/task-init.json   the task, with its scripts
  templates/*.json              starting points; add your own
  runs/<date>-<name>/           history, with output.log
```

The history is not deleted by itself. Remove old folders from `runs/` when you want the space back.

To uninstall, delete `~/.local/bin/taskmer` and, if you do not need your tasks anymore, `~/.taskmer`.

## Build from source

You need Go 1.27.5 or newer.

```bash
git clone https://github.com/sudo-joaopuser/taskmer.git
cd taskmer
make install    # for the current user, in ~/.local/bin
make test
```

Or, without cloning:

```bash
go install github.com/sudo-joaopuser/taskmer/cmd/taskmer@latest
```

## License

Taskmer is released under the [MIT license](LICENSE).

It is built with open source code, mainly [Bubble Tea](https://github.com/charmbracelet/bubbletea) and other libraries by
Charm. Their licenses are in [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt), and inside the program itself:
`taskmer licenses`.
