//go:build js && wasm

// The wasm program lets the web site draw with the same code as the desktop.
//
// It keeps no state that matters: a request says everything about a picture,
// so any number of workers can each draw some tiles of the same one.
package main

import (
	"encoding/json"
	"fmt"
	"image"
	"syscall/js"
	"time"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/sky"
	"github.com/apetresc/mainichigo/internal/theme"
)

// spec describes one picture.
type spec struct {
	W, H   int
	SGF    string
	Themes []theme.Theme // later ones win
	Move   *int          // instead of going by the clock
	Time   int64         // milliseconds since 1970
	Offset int           // minutes east of UTC
	Zone   string        // IANA name, for the sun
}

type scene struct {
	spec  spec
	frame render.Frame
	game  *goban.Game
	look  theme.Look
	pic   *render.Picture
	now   time.Time
	warn  []string
}

var (
	scenes = map[string]*scene{} // by the text of the request
	recent []string
	games  = map[string]*goban.Game{}
)

func open(request string) (*scene, error) {
	if s := scenes[request]; s != nil {
		return s, nil
	}
	s := &scene{}
	if err := json.Unmarshal([]byte(request), &s.spec); err != nil {
		return nil, err
	}
	p := s.spec
	if p.W < 1 || p.H < 1 || p.W*p.H > 40_000_000 {
		return nil, fmt.Errorf("cannot draw a %dx%d picture", p.W, p.H)
	}
	if s.game = games[p.SGF]; s.game == nil {
		g, err := goban.Load(p.SGF)
		if err != nil {
			return nil, err
		}
		if len(games) > 8 {
			clear(games)
		}
		games[p.SGF], s.game = g, g
	}
	look, errs := theme.Resolve(p.Themes...)
	for _, err := range errs {
		s.warn = append(s.warn, err.Error())
	}
	s.look = look
	s.now = time.UnixMilli(p.Time).In(time.FixedZone("", p.Offset*60))
	place, ok := sky.Zone(p.Zone)
	if !ok {
		place = sky.Place{Lat: 40, Lon: float64(p.Offset) / 4}
	}
	move := look.Curve.Move(s.now, len(s.game.Moves))
	if p.Move != nil {
		move = *p.Move
	}
	s.frame = render.Frame{Pos: s.game.At(move), Light: look.LightAt(s.now, place), Style: look.Style, Values: look.Values}

	scenes[request] = s
	if recent = append(recent, request); len(recent) > 6 {
		delete(scenes, recent[0])
		recent = recent[1:]
	}
	return s, nil
}

// plan(old, new) says what to draw to get from one picture to another, and
// describes the new one.
func plan(args []js.Value) (any, error) {
	s, err := open(args[1].String())
	if err != nil {
		return nil, err
	}
	var old *render.Frame
	if args[0].Type() == js.TypeString {
		if o, err := open(args[0].String()); err == nil && o.spec.W == s.spec.W && o.spec.H == s.spec.H {
			old = &o.frame
		}
	}
	areas, pic := render.Plan(old, s.frame, s.spec.W, s.spec.H)
	s.pic = pic
	out := struct {
		Areas                          [][4]int
		Move, Total                    int
		Next                           int64
		Style, Curve                   string
		Players, Event, Played, Result string
		Warnings                       []string
	}{
		Areas: [][4]int{}, Move: s.frame.Pos.Number, Total: len(s.game.Moves),
		Style: s.look.Style.Name, Curve: s.look.Curve.String(),
		Players: s.game.Info.Title(), Event: s.game.Info.Event, Played: s.game.Info.Date, Result: s.game.Info.Outcome(),
		Warnings: s.warn,
	}
	if next, ok := s.look.Curve.Next(s.now, out.Total); ok {
		out.Next = next.UnixMilli()
	}
	for _, r := range areas {
		out.Areas = append(out.Areas, [4]int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()})
	}
	text, err := json.Marshal(out)
	return string(text), err
}

// draw(request, x, y, w, h, pixels) fills a Uint8ClampedArray with one tile.
func draw(args []js.Value) (any, error) {
	s, err := open(args[0].String())
	if err != nil {
		return nil, err
	}
	at := s.frame.Scene(s.spec.W, s.spec.H)
	if s.pic == nil {
		s.pic = s.frame.Style.New(at, s.frame.Values)
	}
	x, y, w, h := args[1].Int(), args[2].Int(), args[3].Int(), args[4].Int()
	pix := make([]byte, w*h*4)
	s.pic.Draw(at, render.Surface{Pix: pix, Stride: w * 4, Order: render.RGBA, At: image.Pt(x, y)}, image.Rect(x, y, x+w, y+h))
	js.CopyBytesToJS(args[5], pix)
	return nil, nil
}

func styles([]js.Value) (any, error) {
	type style struct {
		Name, Summary string
		Params        []render.Param
	}
	var list []style
	for _, st := range render.Finished() {
		list = append(list, style{st.Name, st.Summary, st.Params})
	}
	text, err := json.Marshal(list)
	return string(text), err
}

func main() {
	for name, f := range map[string]func([]js.Value) (any, error){"plan": plan, "draw": draw, "styles": styles} {
		js.Global().Set("mainichigo_"+name, js.FuncOf(func(_ js.Value, args []js.Value) any {
			v, err := f(args)
			if err != nil {
				return js.Global().Get("Error").New(err.Error())
			}
			return v
		}))
	}
	js.Global().Call("mainichigo_ready")
	select {}
}
