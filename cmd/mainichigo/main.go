// Mainichigo plays out a game of Go on your wallpaper over the course of a day.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/apetresc/mainichigo/internal/autostart"
	"github.com/apetresc/mainichigo/internal/config"
	"github.com/apetresc/mainichigo/internal/daemon"
	"github.com/apetresc/mainichigo/internal/desktop"
	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/source"
	"github.com/apetresc/mainichigo/internal/theme"
)

// version is set by the release build.
var version = ""

const usage = `Mainichigo plays out a game of Go on your wallpaper over the course of a day.

Usage: mainichigo <command>

  install     start now, and again whenever you log in
  uninstall   stop doing that
  run         show the wallpaper until interrupted
  status      say what is being played
  reload      re-read the config file and look for a better game

  config      create the config file if there is none, and print where it is
  styles      list the styles and their settings
  render      draw one picture to a file ("mainichigo render -h" for details)
  version     print the version
`

func main() {
	if version == "" {
		version = "dev"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
	}
	source.Version = version
	if len(os.Args) < 2 {
		fmt.Print(usage)
		return
	}
	commands := map[string]func([]string) error{
		"install": install, "uninstall": uninstall, "run": runDaemon, "status": status, "reload": reload,
		"config": configure, "styles": styles, "render": renderOne,
		"version": func([]string) error { fmt.Println("mainichigo", version); return nil },
		"help":    func([]string) error { fmt.Print(usage); return nil },
	}
	name := strings.TrimLeft(os.Args[1], "-")
	if name == "h" {
		name = "help"
	}
	cmd, ok := commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "mainichigo: there is no %q command\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err := cmd(os.Args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "mainichigo:", err)
		os.Exit(1)
	}
}

func cacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "mainichigo")
	return dir, os.MkdirAll(dir, 0o755)
}

func logf(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

func runDaemon([]string) error {
	dir, err := cacheDir()
	if err != nil {
		return err
	}
	requests, unlisten, err := daemon.Listen(dir)
	if err != nil {
		return err
	}
	defer unlisten()
	// The program sleeps nearly all the time. Hand memory back rather than
	// keep it for a next frame that is minutes away.
	debug.SetGCPercent(50)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return desktop.Main(func() error {
		return (&daemon.Daemon{CacheDir: dir, Log: logf}).Run(ctx, requests)
	})
}

func ask(command string) (daemon.Status, error) {
	dir, err := cacheDir()
	if err != nil {
		return daemon.Status{}, err
	}
	return daemon.Send(dir, command)
}

func status([]string) error {
	s, err := ask("status")
	if err != nil {
		return err
	}
	printStatus(os.Stdout, s, time.Now())
	return nil
}

func reload([]string) error {
	s, err := ask("reload")
	if err != nil {
		return err
	}
	if s.Config != "" {
		return errors.New(s.Config)
	}
	fmt.Println("Reloaded.")
	return nil
}

func printStatus(w io.Writer, s daemon.Status, now time.Time) {
	if s.Title == "" {
		fmt.Fprintln(w, "Still looking for today's game.")
		return
	}
	fmt.Fprintln(w, s.Title)
	if s.Players != s.Title {
		fmt.Fprintln(w, s.Players)
	}
	if detail := strings.Join(nonempty(s.Event, s.Date), ", "); detail != "" {
		fmt.Fprintln(w, detail)
	}
	if s.Note != "" {
		fmt.Fprintf(w, "\n%s\n", wrap(s.Note, 76))
	}
	fmt.Fprintln(w)
	if s.Finished {
		line := fmt.Sprintf("Finished after %d moves.", s.Total)
		if s.Result != "" {
			line += " " + s.Result + "."
		}
		fmt.Fprintln(w, line)
	} else {
		fmt.Fprintf(w, "Move %d of %d", s.Move, s.Total)
		if d := s.Next.Sub(now); d > 0 {
			fmt.Fprintf(w, ", next at %s", s.Next.Local().Format("15:04:05"))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "Style %s, curve %s, shown through %s\n", s.Style, s.Curve, s.Method)
	fmt.Fprintf(w, "From %s\n", s.From)
	if s.StandIn {
		fmt.Fprintln(w, "This is a stand-in: a source you prefer did not answer, and will be tried again.")
	}
	if s.Config != "" {
		fmt.Fprintf(w, "\nYour config file has a mistake, so earlier settings are still in use:\n%s\n", s.Config)
	}
}

func nonempty(list ...string) []string {
	var out []string
	for _, s := range list {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func wrap(text string, width int) string {
	var out strings.Builder
	for i, para := range strings.Split(text, "\n\n") {
		if i > 0 {
			out.WriteString("\n\n")
		}
		col := 0
		for _, word := range strings.Fields(para) {
			n := len([]rune(word))
			if col > 0 && col+1+n > width {
				out.WriteByte('\n')
				col = 0
			} else if col > 0 {
				out.WriteByte(' ')
				col++
			}
			out.WriteString(word)
			col += n
		}
	}
	return out.String()
}

func install([]string) error {
	if _, err := ask("status"); err == nil {
		// Let the login service take over from a copy started by hand.
		if _, err := ask("quit"); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	r, err := autostart.Install()
	if err != nil {
		return err
	}
	fmt.Println("Set up", r.Did+".")
	if r.Started {
		fmt.Println("Mainichigo is running. Try \"mainichigo status\".")
	} else {
		fmt.Println("It will start the next time you log in. To start it now: mainichigo run")
	}
	if r.Todo != "" {
		fmt.Println("\n" + r.Todo)
	}
	if others := desktop.Rivals(); len(others) > 0 {
		fmt.Printf("\nAlso running: %s. Two wallpaper programs hide each other, so stop\nthat from starting if you want to see this one.\n", strings.Join(others, ", "))
	}
	return nil
}

func uninstall([]string) error {
	did, err := autostart.Uninstall()
	if err != nil {
		return err
	}
	if _, err := ask("quit"); err == nil {
		did = true
	}
	if did {
		fmt.Println("Mainichigo will no longer start by itself.")
	} else {
		fmt.Println("There was nothing to undo.")
	}
	return nil
}

func configure([]string) error {
	path, err := config.Path()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := source.WriteFile(path, []byte(config.Template)); err != nil {
			return err
		}
	}
	fmt.Println(path)
	_, err = config.Load()
	return err
}

func styles([]string) error {
	for i, st := range render.Finished() {
		if i > 0 {
			fmt.Println()
		}
		fmt.Printf("%s\n    %s\n\n    [styles.%s]\n", st.Name, st.Summary, st.Name)
		for _, p := range st.Params {
			value := fmt.Sprint(p.Default)
			switch p.Kind {
			case render.Number:
				value = strconv.FormatFloat(p.Default.(float64), 'g', 3, 64)
			case render.Color, render.Choice:
				value = strconv.Quote(value)
			}
			help := p.Help
			switch p.Kind {
			case render.Number:
				help += fmt.Sprintf(" (%g to %g)", p.Min, p.Max)
			case render.Choice:
				help += " (" + strings.Join(p.Choices, ", ") + ")"
			}
			fmt.Printf("    %-24s # %s\n", p.Key+" = "+value, help)
		}
	}
	return nil
}

func renderOne(args []string) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	out := fs.String("o", "mainichigo.png", "file to write, in PNG format")
	size := fs.String("size", "", "WIDTHxHEIGHT in pixels (default: your screen)")
	at := fs.String("at", "", "time of day, HH:MM (default: now)")
	move := fs.Int("move", -1, "show the board after this many moves, whatever the time")
	style := fs.String("style", "", "style to draw in")
	light := fs.String("light", "", "sun, off, or a time")
	set := map[string]any{}
	fs.Func("set", "style setting, NAME=VALUE; can be repeated", func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return errors.New("want NAME=VALUE")
		}
		set[k] = v
		return nil
	})
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: mainichigo render [options] [game.sgf]\n\nWithout a game, draws today's.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	now := time.Now()
	if *at != "" {
		t, err := time.Parse("15:04", *at)
		if err != nil {
			return fmt.Errorf("-at %q should look like 14:30", *at)
		}
		y, m, d := now.Date()
		now = time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, now.Location())
	}

	var layers []theme.Theme
	var game *goban.Game
	if fs.NArg() > 0 {
		data, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		if game, err = goban.Load(string(data)); err != nil {
			return fmt.Errorf("%s: %w", fs.Arg(0), err)
		}
	} else {
		dir, err := cacheDir()
		if err != nil {
			return err
		}
		today := (&source.Daily{Sources: cfg.Sources, CacheDir: dir, Log: logf}).Get(context.Background(), now)
		game = today.Game
		if cfg.ThemeOfTheDay {
			layers = append(layers, today.Theme)
		}
	}
	layers = append(layers, cfg.Theme, theme.Theme{Style: *style, Light: *light})
	look, errs := theme.Resolve(layers...)
	if errs != nil {
		return errors.Join(errs...)
	}
	if len(set) > 0 {
		layers = append(layers, theme.Theme{Styles: map[string]map[string]any{look.Style.Name: set}})
		if look, errs = theme.Resolve(layers...); errs != nil {
			return errors.Join(errs...)
		}
	}

	w, h := 0, 0
	if *size != "" {
		if n, _ := fmt.Sscanf(*size, "%dx%d", &w, &h); n != 2 || w < 1 || h < 1 || w > 16384 || h > 16384 {
			return fmt.Errorf("-size %q should look like 1920x1080", *size)
		}
	} else if w, h, err = desktop.ScreenSize(); err != nil {
		w, h = 1920, 1080
	}
	n := *move
	if n < 0 {
		n = look.Curve.Move(now, len(game.Moves))
	}
	c := render.NewCanvas(w, h, render.RGBA)
	c.Update(render.Frame{Pos: game.At(n), Light: look.LightAt(now, cfg.Place(now)), Style: look.Style, Values: look.Values})
	if err := desktop.SavePNG(*out, c); err != nil {
		return err
	}
	fmt.Printf("%s: %s, move %d of %d, %s, %dx%d\n", *out, game.Info.Title(), min(n, len(game.Moves)), len(game.Moves), look.Style.Name, w, h)
	return nil
}
