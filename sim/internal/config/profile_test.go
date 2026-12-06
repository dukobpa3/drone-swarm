package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProfile(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "profiles", "swarm.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadProfileDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := LoadProfile(writeProfile(t, dir, `
groups:
  - autopilot: px4
    count: 1
    payloads: [{ model: thermal_cam }]
  - { name: ap, autopilot: ardupilot, sim: builtin, count: 1 }
`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "swarm" || p.World.Sim != "gz" || p.World.Name != "default" {
		t.Errorf("profile defaults: name %q sim %q world %q", p.Name, p.World.Sim, p.World.Name)
	}
	if p.Layout.Kind != "grid" || p.Layout.Spacing != 3 {
		t.Errorf("layout defaults: %+v", p.Layout)
	}
	g := p.Groups[0]
	if g.Name != "px4" || g.Sim != "gz" || g.Payloads[0].Name != "thermal_cam" {
		t.Errorf("group defaults: name %q sim %q payload %q", g.Name, g.Sim, g.Payloads[0].Name)
	}
	if p.Groups[1].Sim != "builtin" {
		t.Errorf("a group's own sim must win, got %q", p.Groups[1].Sim)
	}
	if want := filepath.Join(dir, "models"); len(p.ModelPaths) != 1 || p.ModelPaths[0] != want {
		t.Errorf("model paths %v, want [%s]", p.ModelPaths, want)
	}
}

func TestLoadProfileModelPaths(t *testing.T) {
	dir := t.TempDir()
	p, err := LoadProfile(writeProfile(t, dir, "model_paths: [mine, /abs/models]\ngroups: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "profiles", "mine"), "/abs/models"}
	if strings.Join(p.ModelPaths, ",") != strings.Join(want, ",") {
		t.Fatalf("model paths %v, want %v", p.ModelPaths, want)
	}

	p, err = LoadProfile(writeProfile(t, t.TempDir(), "groups: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ModelPaths) != 0 {
		t.Fatalf("no ../models, want no model paths, got %v", p.ModelPaths)
	}
}

func TestLoadRelativePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeProfile(t, dir, "world: { name: worlds/field.sdf }\ngroups: []\n")
	if err := os.WriteFile(filepath.Join(dir, "lab.yaml"), []byte("run_dir: run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	p, err := LoadProfile(filepath.Join("profiles", "swarm.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ModelPaths) != 1 || !filepath.IsAbs(p.ModelPaths[0]) {
		t.Errorf("model paths %v are not absolute", p.ModelPaths)
	}
	if w := p.WorldPath("/px4/worlds"); !filepath.IsAbs(w) {
		t.Errorf("world path %q is not absolute", w)
	}
	lab, err := LoadLab("lab.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(lab.RunDir) {
		t.Errorf("run dir %q is not absolute", lab.RunDir)
	}
}

func TestDronesLayout(t *testing.T) {
	p := &Profile{
		Layout: Layout{Kind: "grid", Spacing: 2},
		Groups: []Group{{Name: "a", Count: 3}, {Name: "b", Count: 2}},
	}
	drones, err := p.Drones()
	if err != nil {
		t.Fatal(err)
	}
	if len(drones) != 5 || drones[3].Name != "b-0" || drones[3].Index != 3 || drones[3].SysID != 4 {
		t.Fatalf("drones: %+v", drones)
	}
	// 5 drones make a 3-column grid
	if d := drones[4]; d.X != 2 || d.Y != 2 {
		t.Errorf("b-1 at %g,%g, want 2,2", d.X, d.Y)
	}

	p.Layout.Kind = "line"
	drones, err = p.Drones()
	if err != nil {
		t.Fatal(err)
	}
	if d := drones[4]; d.X != 8 || d.Y != 0 {
		t.Errorf("line: b-1 at %g,%g, want 8,0", d.X, d.Y)
	}
}

func TestDronesPlacement(t *testing.T) {
	p := &Profile{
		Layout: Layout{Kind: "line", Spacing: 2},
		Groups: []Group{
			{Name: "hexa", Count: 1, At: []float64{10, 5, 90}},
			{Name: "sat", Count: 4, At: []float64{10, 5, 90}, Ring: &Ring{Radius: 4}},
			{Name: "free", Count: 2},
			{Name: "pin", Count: 2, Positions: [][]float64{{-3, -3}, {-3, 3, 45}}},
		},
	}
	drones, err := p.Drones()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][3]float64{
		"hexa-0": {10, 5, 90},
		"sat-0":  {14, 5, 90}, "sat-1": {10, 9, 90}, "sat-2": {6, 5, 90}, "sat-3": {10, 1, 90},
		// only the groups without a placement are on the layout, from 0,0
		"free-0": {0, 0, 0}, "free-1": {2, 0, 0},
		"pin-0": {-3, -3, 0}, "pin-1": {-3, 3, 45},
	}
	for _, d := range drones {
		if got := [3]float64{d.X, d.Y, d.Yaw}; got != want[d.Name] {
			t.Errorf("%s at %v, want %v", d.Name, got, want[d.Name])
		}
	}
	if drones[5].Name != "free-0" || drones[5].SysID != 6 {
		t.Errorf("placement changed the order: %+v", drones[5])
	}

	p.Groups = []Group{{Name: "sat", Count: 2, Ring: &Ring{Radius: 2, Start: 90}}}
	if drones, err = p.Drones(); err != nil {
		t.Fatal(err)
	}
	if d := drones[0]; d.X != 0 || d.Y != 2 {
		t.Errorf("ring start 90: sat-0 at %g,%g, want 0,2", d.X, d.Y)
	}
}

func TestDronesErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Profile
		want string
	}{
		{"count", Profile{Layout: Layout{Kind: "grid"}, Groups: []Group{{Name: "a"}}}, "count must be at least 1"},
		{"duplicate", Profile{Layout: Layout{Kind: "grid"}, Groups: []Group{{Name: "a", Count: 1}, {Name: "a", Count: 1}}}, "duplicate drone name"},
		{"empty", Profile{Layout: Layout{Kind: "grid"}}, "no drones"},
		{"layout", Profile{Layout: Layout{Kind: "ring"}, Groups: []Group{{Name: "a", Count: 1}}}, `layout.kind "ring"`},
		{"one spot", Profile{Groups: []Group{{Name: "a", Count: 2, At: []float64{0, 0}}}}, "on one spot"},
		{"at", Profile{Groups: []Group{{Name: "a", Count: 1, At: []float64{1}}}}, `group "a": at: want [x, y]`},
		{"radius", Profile{Groups: []Group{{Name: "a", Count: 2, Ring: &Ring{}}}}, "ring.radius"},
		{"positions count", Profile{Groups: []Group{{Name: "a", Count: 2, Positions: [][]float64{{0, 0}}}}}, "1 for 2 drones"},
		{"positions and ring", Profile{Groups: []Group{{Name: "a", Count: 1, Positions: [][]float64{{0, 0}}, Ring: &Ring{Radius: 1}}}}, "either positions or at/ring"},
		{"position", Profile{Groups: []Group{{Name: "a", Count: 1, Positions: [][]float64{{0, 0, 0, 0}}}}}, "positions[0]"},
	} {
		if _, err := tc.p.Drones(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestWorldPathAndName(t *testing.T) {
	p := &Profile{World: World{Name: "baylands"}, path: "/lab/profiles/p.yaml"}
	if got := p.WorldPath("/px4/worlds"); got != "/px4/worlds/baylands.sdf" {
		t.Errorf("world path %q", got)
	}
	p.World.Name = "worlds/field.sdf"
	if got := p.WorldPath("/px4/worlds"); got != "/lab/profiles/worlds/field.sdf" {
		t.Errorf("sdf world path %q", got)
	}
	if got := p.WorldName(); got != "field" {
		t.Errorf("world name %q", got)
	}
}

func TestHomeOffset(t *testing.T) {
	h := Home{Lat: 47.397742, Lon: 8.545594, Alt: 488}
	o := h.Offset(100, 100)
	// 100 m north is about 0.0009 degrees of latitude anywhere
	if d := (o.Lat - h.Lat) * 111320; math.Abs(d-100) > 1 {
		t.Errorf("north offset %g m", d)
	}
	if d := (o.Lon - h.Lon) * 111320 * math.Cos(h.Lat*math.Pi/180); math.Abs(d-100) > 1 {
		t.Errorf("east offset %g m", d)
	}
	if o.Alt != h.Alt {
		t.Errorf("altitude changed: %g", o.Alt)
	}
}

func TestHomeTo(t *testing.T) {
	h := Home{Lat: 37.4121731, Lon: -121.9988787}
	o := h.Offset(-19.6, 28.6)
	x, y := h.To(Origin{Lat: o.Lat, Lon: o.Lon})
	if math.Abs(x+19.6) > 1e-6 || math.Abs(y-28.6) > 1e-6 {
		t.Errorf("To(Offset(-19.6, 28.6)) = %g, %g", x, y)
	}
}
