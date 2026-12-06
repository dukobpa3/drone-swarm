package config

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Profile is one swarm setup: a world and groups of drones placed on a layout.
type Profile struct {
	Name   string  `yaml:"name"`
	World  World   `yaml:"world"`
	Layout Layout  `yaml:"layout"`
	Groups []Group `yaml:"groups"`
	// ModelPaths are directories with gz models (payloads, bases), relative
	// to the profile. Default: ../models next to the profiles directory.
	ModelPaths []string `yaml:"model_paths"`

	path string
}

type World struct {
	// Sim is the shared simulator: "gz" or "none" (every drone brings its own
	// physics, e.g. PX4 SIH or ArduPilot builtin).
	Sim string `yaml:"sim"`
	// Name is a world from PX4's gz worlds directory, or a path to an .sdf file.
	Name string `yaml:"name"`
	GUI  bool   `yaml:"gui"`
	Home *Home  `yaml:"home"`
	// StepMS is the physics step in milliseconds, set on the running world.
	// 0 keeps the world's own, or 1 ms when ArduPilot drones are in it.
	StepMS float64 `yaml:"step_ms"`
}

type Home struct {
	Lat float64 `yaml:"lat"`
	Lon float64 `yaml:"lon"`
	Alt float64 `yaml:"alt"`
}

type Layout struct {
	// Kind is "grid" (default) or "line".
	Kind    string  `yaml:"kind"`
	Spacing float64 `yaml:"spacing"`
	// Columns of the grid; 0 means a square-ish grid.
	Columns int `yaml:"columns"`
	// Origin moves the whole profile: the 0,0 of the layout and of every
	// group's placement stands at this lat/lon instead of at the world's
	// origin. The world and its GPS origin stay as they are.
	Origin *Origin `yaml:"origin"`
}

type Origin struct {
	Lat float64 `yaml:"lat"`
	Lon float64 `yaml:"lon"`
	// Alt is where the drones are put, metres above sea level like the
	// world's elevation: just above the ground, which is rarely at the
	// world's own height away from its origin. A model put under a mesh
	// ground falls through it. Without it drones go at the world's height.
	Alt *float64 `yaml:"alt"`
}

type Group struct {
	// Name prefixes drone names: <name>-0, <name>-1... Defaults to the autopilot.
	Name      string `yaml:"name"`
	Autopilot string `yaml:"autopilot"` // px4 | ardupilot | exec
	Count     int    `yaml:"count"`
	// Sim overrides world.sim for this group: px4 can use "sih",
	// ardupilot "builtin".
	Sim string `yaml:"sim"`

	// px4: airframe model as in PX4's airframes, e.g. gz_x500, sihsim_quadx.
	// ardupilot: --model, e.g. quad, plane, rover.
	Model string `yaml:"model"`
	// ardupilot: copter | plane | rover (selects the binary).
	Vehicle string `yaml:"vehicle"`
	// Parameters applied on top of the autopilot defaults.
	Params map[string]float64 `yaml:"params"`

	// Base is the gz model the vehicle is built from when it has payloads.
	// px4 defaults to the model without its gz_ prefix (gz_x500 -> x500).
	Base string `yaml:"base"`
	// Payloads are gz models mounted on the base with a fixed joint.
	// With payloads, swarmsim spawns the model itself and the autopilot
	// attaches to it.
	Payloads []Payload `yaml:"payloads"`

	// exec: command and environment, expanded with Go templates over Drone,
	// e.g. "{{.Index}}", "{{.SysID}}", "{{.Name}}", "{{.X}}".
	Command []string          `yaml:"command"`
	Env     map[string]string `yaml:"env"`

	// Placement. A group with none of these goes on the profile's layout.
	// Positions are metres, x east and y north of the world origin; yaw is
	// degrees counter-clockwise from east, as in gz.
	//
	// At is [x, y] or [x, y, yaw]: the drone of a group of one, or the centre
	// of the group's ring.
	At []float64 `yaml:"at"`
	// Ring spreads the group evenly on a circle around At.
	Ring *Ring `yaml:"ring"`
	// Positions place each drone of the group: count entries of [x, y] or
	// [x, y, yaw].
	Positions [][]float64 `yaml:"positions"`
}

type Ring struct {
	Radius float64 `yaml:"radius"`
	// Start is the direction of the first drone from the centre, degrees
	// counter-clockwise from east; the others follow counter-clockwise.
	Start float64 `yaml:"start"`
}

type Payload struct {
	// Name is unique on the vehicle and scopes the payload's topics.
	// Defaults to the model name.
	Name  string `yaml:"name"`
	Model string `yaml:"model"`
	// Pose on the base: x y z [roll pitch yaw], metres and radians.
	Pose []float64 `yaml:"pose"`
}

// Drone is one vehicle after groups are expanded.
type Drone struct {
	Group *Group
	Name  string
	// Index is unique across the whole swarm. PX4 and ArduPilot derive their
	// instance ports from it, so different autopilots never share ports.
	Index int
	SysID int
	// Position in metres, x east, y north, z up, and yaw in degrees
	// counter-clockwise from east.
	X, Y, Z, Yaw float64
}

// LoadProfile reads a profile. Its paths become absolute: processes such as gz
// run in their own directories.
func LoadProfile(path string) (*Profile, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := loadYAML(path, &p); err != nil {
		return nil, err
	}
	p.path = path
	if p.Name == "" {
		p.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	p.World.setDefaults()
	p.Layout.setDefaults()
	for i := range p.Groups {
		p.Groups[i].setDefaults(p.World.Sim)
	}
	p.resolveModelPaths()
	return &p, nil
}

func (w *World) setDefaults() {
	if w.Sim == "" {
		w.Sim = "gz"
	}
	if w.Name == "" {
		w.Name = "default"
	}
}

func (l *Layout) setDefaults() {
	if l.Kind == "" {
		l.Kind = "grid"
	}
	if l.Spacing == 0 {
		l.Spacing = 3
	}
}

func (g *Group) setDefaults(worldSim string) {
	if g.Name == "" {
		g.Name = g.Autopilot
	}
	if g.Sim == "" {
		g.Sim = worldSim
	}
	for j := range g.Payloads {
		if g.Payloads[j].Name == "" {
			g.Payloads[j].Name = g.Payloads[j].Model
		}
	}
}

// resolveModelPaths makes model paths absolute, relative to the profile, or
// defaults them to ../models when that exists.
func (p *Profile) resolveModelPaths() {
	base := filepath.Dir(p.path)
	if len(p.ModelPaths) == 0 {
		if def := filepath.Join(base, "..", "models"); dirExists(def) {
			p.ModelPaths = []string{filepath.Clean(def)}
		}
		return
	}
	for i, mp := range p.ModelPaths {
		p.ModelPaths[i] = expand(base, mp)
	}
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (p *Profile) Path() string { return p.path }

// WorldPath resolves the world name against a worlds directory unless it is
// already a path to an .sdf file.
func (p *Profile) WorldPath(worldsDir string) string {
	if strings.HasSuffix(p.World.Name, ".sdf") {
		return expand(filepath.Dir(p.path), p.World.Name)
	}
	return filepath.Join(worldsDir, p.World.Name+".sdf")
}

// WorldName is the <world name> gz uses in topics. PX4's worlds name the world
// after the file, which is what this assumes.
func (p *Profile) WorldName() string {
	return strings.TrimSuffix(filepath.Base(p.World.Name), ".sdf")
}

// Drones expands groups in order and places them on the layout.
func (p *Profile) Drones() ([]Drone, error) {
	var drones []Drone
	names := map[string]bool{}
	for gi := range p.Groups {
		g := &p.Groups[gi]
		if g.Count < 1 {
			return nil, fmt.Errorf("group %q: count must be at least 1", g.Name)
		}
		for i := 0; i < g.Count; i++ {
			name := fmt.Sprintf("%s-%d", g.Name, i)
			if names[name] {
				return nil, fmt.Errorf("duplicate drone name %q: give groups distinct names", name)
			}
			names[name] = true
			drones = append(drones, Drone{Group: g, Name: name, Index: len(drones), SysID: len(drones) + 1})
		}
	}
	if len(drones) == 0 {
		return nil, fmt.Errorf("%s: no drones, add at least one group", p.path)
	}
	if err := p.place(drones); err != nil {
		return nil, err
	}
	return drones, nil
}

// place puts groups with their own placement where they ask, and the rest on
// the layout, in order.
func (p *Profile) place(drones []Drone) error {
	var onLayout []*Drone
	for i := 0; i < len(drones); {
		g := drones[i].Group
		group := drones[i : i+g.Count]
		i += g.Count
		if !g.placed() {
			for j := range group {
				onLayout = append(onLayout, &group[j])
			}
			continue
		}
		if err := g.place(group); err != nil {
			return fmt.Errorf("group %q: %w", g.Name, err)
		}
	}
	if len(onLayout) == 0 {
		return nil
	}
	cols := p.Layout.Columns
	switch p.Layout.Kind {
	case "line":
		cols = len(onLayout)
	case "grid":
		if cols <= 0 {
			cols = int(math.Ceil(math.Sqrt(float64(len(onLayout)))))
		}
	default:
		return fmt.Errorf("layout.kind %q: use grid or line", p.Layout.Kind)
	}
	for i, d := range onLayout {
		d.X = float64(i%cols) * p.Layout.Spacing
		d.Y = float64(i/cols) * p.Layout.Spacing
	}
	return nil
}

func (g *Group) placed() bool { return g.At != nil || g.Ring != nil || g.Positions != nil }

func (g *Group) place(group []Drone) error {
	if g.Positions != nil {
		if g.At != nil || g.Ring != nil {
			return fmt.Errorf("positions: give either positions or at/ring")
		}
		if len(g.Positions) != g.Count {
			return fmt.Errorf("positions: %d for %d drones", len(g.Positions), g.Count)
		}
		for i, pos := range g.Positions {
			if err := setPose(&group[i], pos); err != nil {
				return fmt.Errorf("positions[%d]: %w", i, err)
			}
		}
		return nil
	}
	var centre Drone
	if g.At != nil {
		if err := setPose(&centre, g.At); err != nil {
			return fmt.Errorf("at: %w", err)
		}
	}
	if g.Ring == nil {
		if g.Count > 1 {
			return fmt.Errorf("at puts %d drones on one spot: add a ring or positions", g.Count)
		}
		group[0].X, group[0].Y, group[0].Yaw = centre.X, centre.Y, centre.Yaw
		return nil
	}
	if g.Ring.Radius <= 0 {
		return fmt.Errorf("ring.radius must be above 0")
	}
	for i := range group {
		a := (g.Ring.Start + 360*float64(i)/float64(g.Count)) * math.Pi / 180
		group[i].X = round(centre.X + g.Ring.Radius*math.Cos(a))
		group[i].Y = round(centre.Y + g.Ring.Radius*math.Sin(a))
		group[i].Yaw = centre.Yaw
	}
	return nil
}

func setPose(d *Drone, pos []float64) error {
	if len(pos) != 2 && len(pos) != 3 {
		return fmt.Errorf("want [x, y] or [x, y, yaw], got %v", pos)
	}
	d.X, d.Y = pos[0], pos[1]
	if len(pos) == 3 {
		d.Yaw = pos[2]
	}
	return nil
}

// round keeps ring positions free of float noise (4e-16 or -0 instead of 0).
func round(v float64) float64 {
	r := math.Round(v*1e6) / 1e6
	if r == 0 {
		return 0
	}
	return r
}

// To returns how far o is from h, in metres east and north: the inverse of
// Offset.
func (h Home) To(o Origin) (x, y float64) {
	const r = 6378137.0
	y = (o.Lat - h.Lat) * math.Pi / 180 * r
	x = (o.Lon - h.Lon) * math.Pi / 180 * r * math.Cos(h.Lat*math.Pi/180)
	return x, y
}

// Offset returns the home moved by x east and y north metres.
func (h Home) Offset(x, y float64) Home {
	const r = 6378137.0
	return Home{
		Lat: h.Lat + (y/r)*180/math.Pi,
		Lon: h.Lon + (x/(r*math.Cos(h.Lat*math.Pi/180)))*180/math.Pi,
		Alt: h.Alt,
	}
}
