# The game of the day

`queue/` holds the games picked for particular days. Any day without one gets a game from `reserve/`, chosen by date, so nothing breaks if the queue runs dry.

To see your own games on your own desktop, you need none of this: put them in a folder and use a `dir` source, as `mainichigo config` shows. The queue is for a feed that others follow.

## Queue a game

From the top of the repository:

```sh
go run ./cmd/curator list                       # what is coming up
go run ./cmd/curator add ~/Downloads/game.sgf   # the next free day
go run ./cmd/curator add -day 2026-12-25 -title "A quiet one" \
    -style kaya -set kaya.light=window -curve "linear 08:00-22:00" \
    https://online-go.com/game/12345
go run ./cmd/curator serve                      # preview it, queue and all
```

`add` writes two files named after the day. Commit and push them to publish. Without `-day` it takes the next free one, so a loop queues a whole folder:

```sh
for game in ~/Downloads/*.sgf; do go run ./cmd/curator add "$game"; done
```

- `2026-12-25.sgf` is the record, reduced to the main line and the facts about the game. Use `-raw` to keep comments and variations, but check first that you may publish them.
- `2026-12-25.toml` is optional, and you can write it by hand:

```toml
title = "A quiet one"
note = """
Why this game. A blank line starts a new paragraph.
"""
style = "kaya"
curve = "linear 08:00-22:00"

[styles.kaya]
light = "window"
```

Anything about the look is a suggestion: readers' own settings win. Leave it out and they get their defaults.

A game that has been used before is refused. To bring one back on purpose, give `add` the `-repeat` option, or put `repeat = true` at the top of the `.toml` file.

To move or drop a game, rename or delete its files.

## When it goes out

The site and feed are rebuilt on every push and once a day. A picked game is in the feed from two days before its day.

**Publish a game by 10:00 UTC the day before.** That is when its day begins in the first time zone. If you are later than that, people whose day has begun see a game from `reserve/` and switch to yours within about an hour. That works until the day begins in UTC. After that, whatever people have is what they keep.

GitHub stops scheduled builds after 60 days without activity in a repository, and mails you first. If that happens, copies of the program fall back to the same reserve games they would have been sent.

Adding a game to `reserve/` changes which game each unpicked day gets, and older copies of the program will not know about it.

## Let an agent pick

[AGENTS.md](AGENTS.md) tells an agent how to pick a game a day. Any agent will do that can run commands, search the web and start on a schedule. To set one up:

1. Give it a GitHub account of its own, and add that as a collaborator. The checks let you change anything, so an agent that uses your account has no limits.
2. Sign in to that account and make a classic token with the `public_repo` scope and **not** `workflow`. A fine-grained token does not work for a collaborator. Give it to the agent as `GH_TOKEN`, and run `gh auth setup-git` once so that `git push` uses it too.
3. Set `git config user.name` and `user.email` where the agent runs.
4. Start it every day at 09:00 UTC with something like: *Follow games/AGENTS.md in this repository to pick tomorrow's game, and report what you did.* Name the file, since many agents only look for instructions at the top of a repository.

In a fork, also allow auto-merge, and add a ruleset for the default branch that requires a pull request and the checks `games` and `queue-only`.

## Your own feed

Fork the repository, change `feed.toml`, enable GitHub Pages with "GitHub Actions" as the source, and give people the address:

```toml
[[source]]
type = "feed"
url = "https://you.github.io/mainichigo/feed.xml"
```

To use a domain of your own, set it under Settings > Pages as well as in `feed.toml`. GitHub then redirects the old address, so programs that already follow it carry on.
