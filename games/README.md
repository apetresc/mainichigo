# The game of the day

`queue/` holds the games picked for particular days. Any day without one gets a game from `reserve/`, chosen by date, so nothing breaks if the queue runs dry.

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

This writes two files named after the day. Commit and push them to publish.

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

To move or drop a game, rename or delete its files.

## When it goes out

The site and feed are rebuilt on every push and once a day. The feed reaches two days ahead so that every time zone, and every computer that is offline at midnight, has its game in time. **Queue a game at least two days ahead**, because some readers may already have fetched whatever was there before.

GitHub stops scheduled builds after 60 days without activity in a repository, and mails you first. If that happens, copies of the program fall back to the same reserve games they would have been sent.

Adding a game to `reserve/` changes which game each unpicked day gets, and older copies of the program will not know about it.

## Your own feed

Fork the repository, change `feed.toml`, enable GitHub Pages with "GitHub Actions" as the source, and give people the address:

```toml
[[source]]
type = "feed"
url = "https://you.github.io/mainichigo/feed.xml"
```
