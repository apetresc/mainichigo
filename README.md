# Mainichigo

A wallpaper that plays one game of [Go](https://en.wikipedia.org/wiki/Go_(game)) a day. It starts at midnight with an empty board, and stones land while you get on with other things.

By default it follows a [curated feed](https://apetresc.github.io/mainichigo/), so everyone who runs it watches the same game on the same day. You can also point it at your own games.

| | | |
|---|---|---|
| ![classic](docs/classic.jpg) **classic**, the original look | ![kaya](docs/kaya.jpg) **kaya**, lit by the sun as it crosses your sky | ![ink](docs/ink.jpg) **ink**, brushed on handmade paper |

It is a single native program with nothing else to install. It is the successor to `pymainichigo`, which needed Python, Processing and Xvfb.

## Install

Download it for your system from the [releases page](https://github.com/apetresc/mainichigo/releases/latest), or build it with Go:

```sh
go install github.com/apetresc/mainichigo/cmd/mainichigo@latest
```

Then start it, now and at every login:

```sh
mainichigo install
```

`mainichigo status` says what you are looking at, and `mainichigo uninstall` undoes the above. On macOS, problems are logged to `~/Library/Logs/mainichigo.log`.

If you already run a wallpaper program such as hyprpaper or swaybg, stop it first. Two of them hide each other.

### What it runs on

| Desktop | How | Tested |
|---|---|---|
| Wayland with a layer shell (Hyprland, Sway, river, niri, labwc, …) | draws the background itself, stones fade in | on Sway, automatically |
| X11 window managers (i3, bspwm, Openbox, …) | draws the root window | on a bare X server |
| GNOME, KDE, Cinnamon, MATE, Xfce | sets the wallpaper | only the commands it sends |
| LXDE, LXQt | sets the wallpaper; if you have several monitors, see below | on both in Debian 13, LXQt on X11 and Wayland |
| macOS | sets the wallpaper; if you use several Spaces, see below | on macOS 27 |
| Windows | sets the wallpaper | not yet: reports welcome |
| anything else | runs a command of yours for each picture | yes |

## Settings

`mainichigo config` creates a commented config file and prints where it is. Every setting is optional. For example:

```toml
style = "kaya"
curve = "sigmoid"

[styles.kaya]
tilt = 0
light = "window"
```

Changes apply within a minute, or at once with `mainichigo reload`. `mainichigo styles` lists everything each style can do, and the [web site](https://apetresc.github.io/mainichigo/#styles) lets you try them and copy the result.

**Look.** A game from the feed can bring its own style, colours, light and curve. Anything you set yourself wins. With `theme_of_the_day = false` you only take the moves.

**Curve.** This is how the game is spread over the day: `linear` for evenly, `sigmoid` for mostly between 9:00 and 21:00, either one squeezed into a window (`linear 09:00-18:00`), or your own schedule (`09:00 0%, 12:00 40%, 18:00 100%`).

**Light.** Styles that react to light follow the real sun for your location. That is guessed from your time zone unless you set `location`, and never leaves your computer.

**Sources.** Games can come from the feed, any RSS or Atom feed that links to SGF files, a player on [online-go.com](https://online-go.com), a folder, a single file, a web address with the date in it, or the output of a script. List several `[[source]]` blocks and it uses the first one that has a game. If none does, it plays one of the famous games built into the program.

**Pictures.** `output.save` keeps a PNG up to date for a lock screen or anything else, and `mainichigo render` draws a single one at any size.

**Several monitors on LXDE and LXQt.** LXDE's file manager lets a program change only the first monitor, so the others keep the wallpaper you gave them. LXQt on X11 stretches one picture over all of them, unless you tick "Individual wallpaper for each monitor" in its desktop preferences. On Wayland it needs no help.

**Spaces on macOS.** Every Space has a wallpaper of its own, and macOS lets a program change only the one in view. With one Space there is nothing to do. If you use several, set `output.all_spaces = true`, and each of the others is brought up to date when you switch to it. You may glimpse the old board as it does.

## The feed

The feed is ordinary RSS with a few extra elements: the day each game is for, the SGF itself, and an optional look.

```xml
<item>
  <title>The game of the century</title>
  <enclosure url="https://…/days/2026-12-25.sgf" type="application/x-go-sgf" length="1700"/>
  <go:day>2026-12-25</go:day>
  <go:note>Go Seigen, nineteen years old, opened against the Meijin…</go:note>
  <go:sgf>(;GM[1]FF[4]SZ[19]…)</go:sgf>
  <go:look style="kaya" curve="linear 08:00-22:00">
    <go:set style="kaya" name="light">window</go:set>
  </go:look>
</item>
```

The `go` prefix stands for `https://apetresc.github.io/mainichigo/ns/1`. A feed can only suggest visual settings, and values that make no sense are ignored, so following someone else's feed is safe.

[games/README.md](games/README.md) explains how to queue games and publish a feed, including one of your own.

## How it works

A style compiles the position, the light and your settings into a function from a pixel to a colour. That makes a picture easy to draw in parallel and cheap to update: when a stone lands, only the area around it is drawn again. The same code, compiled to WebAssembly, draws the web site.

```
cmd/mainichigo     the program
cmd/curator        fills the queue, builds the feed and the web site
cmd/wasm           the renderer for the web site
internal/render    the styles
internal/desktop   one file for each way of showing a wallpaper
internal/source    one type for each place games come from
games/             the queue and the built-in games
site/              the web site
```

To add a style, write a `render.Style` and add it to the list in `internal/render/style.go`. Its settings then work in the config file, in feeds and on the web site.

`go test ./...` runs the tests. With `MAINICHIGO_DESKTOP=1` they also run the wallpaper in a headless Sway, which needs `sway` and `grim`, and through `pcmanfm` and `pcmanfm-qt` on a virtual X server, which needs those two, `Xvfb`, `openbox`, `dbus-daemon` and ImageMagick.

## Credits

The classic style is adapted from [kqr](https://github.com/kqr)'s [sketch](https://github.com/kqr/gists/blob/master/algorithms/proceduralgeneration/goboard.pde), which started all this. Most of the built-in records come from [Andries Brouwer's collection](https://homepages.cwi.nl/~aeb/go/games/).

Mainichigo is free software under the [GPL, version 3](LICENSE). See [NOTICE](NOTICE) for the parts by others.
