# drone-swarm-sim

`swarmsim` runs a simulated drone swarm from one profile in one console: the
gz world, then every drone, with all output merged and prefixed per process.
Ctrl+C stops everything; if the gz server dies, everything stops with an error.
If a PX4 startup hangs (90 s), swarmsim stops the swarm and prints the last
lines of that drone's log; the `Startup script returned with return value: 2`
PX4 logs afterwards comes from that stop, not from the hang.

```bash
go build -o bin/swarmsim ./cmd/swarmsim
./bin/swarmsim check profiles/px4-4x-gz.yaml   # validate, print drones, ports, commands
./bin/swarmsim up profiles/px4-4x-gz.yaml
```

or `go install github.com/dukobpa3/drone-swarm-sim/cmd/swarmsim@latest`.

## Two files

- **lab.yaml** says what is installed on this machine (gz, PX4 build,
  ArduPilot build, ardupilot_gazebo). It is not in this repo: copy
  `lab.example.yaml` next to your checkouts. swarmsim looks for `--lab`, then
  `$SWARM_LAB`, then `lab.yaml` in the current directory or a parent, then
  `~/.config/swarmsim/lab.yaml`.
- **profiles/*.yaml** say what to run, with no paths into the lab.

swarmsim does not install or build autopilots or simulators. It checks that
what `lab.yaml` points at exists and fails with an error naming what is
missing.

## Backends

| autopilot | sim | notes |
|---|---|---|
| `px4` | `gz` | joins the shared world (`PX4_GZ_STANDALONE`), `model: gz_x500` etc. |
| `px4` | `sih` | PX4's own physics, `model: sihsim_quadx` |
| `ardupilot` | `gz` | joins the shared world, `model: iris_with_ardupilot` (default) or another ardupilot_gazebo model swarmsim knows the frame of |
| `ardupilot` | `builtin` | `vehicle: copter\|plane\|rover`; not run end to end yet |
| `exec` | any | any command per drone, Go templates over `.Name .Index .SysID .X .Y .Z .Yaw .Lat .Lon .Alt .Dir .World` |

The gz server is started by swarmsim, not by the first PX4, so no drone is
special. The GUI starts after the last drone: a GUI that connects while a
model is being created can miss it (the model is in the world, not in the
GUI's entity tree). gz drones keep the world's own origin unless the profile sets
`world.home`. PX4 and ArduPilot drones share one world (`profiles/mixed-gz.yaml`).

## Physics step

`world.step_ms` sets the world's physics step once it is up. Without it the
world keeps its own (PX4's worlds: 4 ms), or runs at 1 ms when ArduPilot drones
are in it, so their loop runs at 400 Hz as on a copter. PX4 follows gz time at
any step. The step is the CPU bill: four ArduPilot drones in baylands take
gz 145% and SITL 78% at 1 ms, 40% and 53% at 4 ms; two PX4 and two ArduPilot
at 4 ms, about 40%, 35% and 30%.

At steps over 1 ms swarmsim adapts the ArduPilot drones (up to 10 ms):

- their rotors: ardupilot_gazebo turns each with a P controller on the joint,
  stable while `p_gain·dt/I < 2` (the iris: 1.19 at 1 ms, 4.8 at 4 ms, where
  the rotors never spin up). The model's `p_gain`s are scaled by 1 ms/step.
- their loop: SITL runs one loop per frame, and arming wants the loop at 90%
  of `SCHED_LOOP_RATE` and the gyro at 1.8 times it. Below 720 frames a second
  `SCHED_LOOP_RATE` is set to half the frame rate (125 Hz at 4 ms) unless the
  profile sets it. They hover a little looser: ±14 mm and 3° at 4 ms against
  ±5 mm and 0.4° at 1 ms.

SITL took the physics time of its first JSON frame as elapsed time, so a drone
that joins a world that has run a while (after PX4 drones, or late in a big
swarm) jumped by that much; at 4 ms its gyro rate came out wrong and it barely
flew. drone-lab patches SITL so the first frame advances no time
(`libraries/SITL/SIM_JSON.cpp`, `deltat = 0` while `frame_counter == 0`).

ArduPilot in gz differs from PX4 in what swarmsim does for it:

- PX4 spawns its own model; ArduPilot does not. ardupilot_gazebo's plugin
  inside the model talks JSON over UDP with SITL on port 9002+10·instance, so
  swarmsim writes each drone a copy of the model with its port
  (`<run_dir>/<profile>/<drone>/model.sdf`) and spawns it before SITL starts.
- SITL takes its frame from `--model`, which is `JSON` here, so swarmsim passes
  the model's frame parameters (`gazebo-iris.parm` for the iris).
- SITL's home is the world's origin (`world.home`, else the world's
  `spherical_coordinates`); gz places the drone, and GPS follows from both.
- PX4's worlds without system plugins get them from PX4's server config, so
  `px4` in lab.yaml is needed for them even without PX4 drones.
- SITL exits silently (`exit(1)`, nothing in its log) when the process that
  started it exits: it watches its parent so sim_vehicle.py's children do not
  outlive it. swarmsim stays up, but a SITL started by hand from a script that
  then returns dies a moment later, and in lockstep gz then waits for it.
- At 1 ms, ardupilot_gazebo's iris collision mesh slows gz to a tenth of real
  time (four iris in baylands). Make it a box with the mesh's bounds: in
  iris_with_standoffs, `base_collision` becomes
  `<box><size>0.304 0.473 0.09</size></box>` at pose `-0.008 0.002 -0.006`.

## Placement

Drones go on the profile's `layout` (`grid` or `line`, `spacing` metres apart)
unless their group places them itself. Positions are metres from the world
origin, x east and y north; yaw is degrees counter-clockwise from east, as in
gz.

```yaml
groups:
  - name: hexa
    count: 1
    at: [0, 0]                 # [x, y] or [x, y, yaw]
  - name: sat
    count: 4
    at: [0, 0]                 # the ring's centre and the drones' yaw
    ring: { radius: 4, start: 0 }   # sat-0 east, then counter-clockwise
  - name: pair
    count: 2
    positions: [[-6, 0], [-6, 2, 90]]
```

`layout.origin: { lat, lon, alt }` moves the whole profile: its 0,0 stands
there instead of at the world's origin, and every position above is relative to
it. The world and its GPS origin stay, so missions planned on the map stay
valid. `alt` (metres above sea level, like the world's elevation) is the
height the drones are put at; without it they go at the world's own height,
which away from its origin can be under the ground, and a model put under a
mesh ground falls through it. Put them a little above the ground: they settle. With
the GUI on, its camera moves to the origin once the GUI is up, looking at it as
gz's default camera looks at the world's origin.

Groups without a placement fill the layout from 0,0 as before; swarmsim does
not check that placed drones keep clear of them. `profiles/ap-hexa-sats.yaml`
is a hexa with four satellites, all iris until the hexa has a model.

Each drone gets a swarm-wide index; MAVLink sysid is index + 1. PX4 ports come
from the index (GCS 18570+i → 14550, API 14580+i → 14540+i), ArduPilot sends
SERIAL0 to 14550 and serves SERIAL1 on TCP 5762+10·i. `check` prints them.
PX4 indexes above 9 are refused: PX4 gives them all offboard port 14549.

Per-drone working directories (params, missions, logs) live in
`<run_dir>/<profile>/<drone>` and survive between runs; console output is also
in `<run_dir>/<profile>/logs/`.

`params` in a group are set after boot for PX4 (`px4-param set`) and as an
extra defaults file for ArduPilot, which means values saved in a drone's
eeprom win over them.

## Where it is developed

In `sim/` of [dukobpa3/drone-swarm](https://github.com/dukobpa3/drone-swarm).
github.com/dukobpa3/drone-swarm-sim is a mirror of that directory, updated with
`make sim-push` from the monorepo; pull requests go to the monorepo.
