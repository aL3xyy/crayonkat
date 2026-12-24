package status

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// This file is the list of the last games with a detour, below the map.

// pastDetour is one of them.
type pastDetour struct {
	ID, Name   string // Name is the server's.
	When       string
	Going      bool
	Ping, Near string // Near is what the faster server in the same city had.
	Stops      []mapStop
	Known      bool     // False if it's from a version that didn't save the route.
	Map        *mapCard // The route, to put it on the map again.
}

// mapStop is a city on the way.
type mapStop struct{ City, Code string }

func (a *admin) pastDetours(ctx context.Context, here *places.Spot, city string) []pastDetour {
	if a.history == nil {
		return nil
	}
	now := time.Now()
	list := a.detours.get(ctx, now, a.history.Detours)
	for _, s := range list {
		// Nobody may have looked at the page during the game. What was looked up
		// is only kept for a while too.
		a.lookUpRouters(wayOf(s), false)
	}
	return toPastDetours(list, now, true, here, city, a.routers)
}

// wayOf is the route a session remembers.
func wayOf(s connection.Session) connection.Way {
	server, _ := servers.Known(s.Server)
	d := s.Detour
	at := d.At
	if at.IsZero() {
		at = s.Start
	}
	return connection.Way{Server: server, Address: d.Address, Checked: at, Ping: d.Ping,
		Near: servers.Server{City: server.City}, NearAddress: d.NearAddress, NearPing: d.NearPing, Routers: d.Routers, Arrived: d.Arrived}
}

func toPastDetours(list []connection.Session, now time.Time, measuring bool, here *places.Spot, city string, book Routers) []pastDetour {
	var past []pastDetour
	for _, s := range list {
		way := wayOf(s)
		if way.Server.ID == "" {
			continue // The server list doesn't have it anymore.
		}
		// The same as for a route of now, only with the numbers of then.
		box := connection.Box{Server: way.Server, Picked: true, Numbers: connection.Numbers{Average: way.Ping}}
		status := connection.Status{On: true, Tunnel: s.Detour.Tunnel, Way: way, Game: box, Servers: []connection.Box{box}}
		c := toMapCard(status, toWayCard(status, now), here, book)
		c.Key = fmt.Sprint("-", s.Start.Unix())
		c.Data.Guess = city
		d := pastDetour{ID: fmt.Sprint("detour", c.Key), Name: way.Server.Name(), When: outageTime(s.Start.In(now.Location()), now), Going: s.State == connection.Going && measuring,
			Ping: shortTime(way.Ping), Near: shortTime(way.NearPing), Known: len(way.Routers) > 0, Map: c}
		for _, step := range c.Data.Steps {
			if step.Spot != nil {
				d.Stops = append(d.Stops, mapStop{step.City, step.Code})
			}
		}
		past = append(past, d)
	}
	return past
}

// PastSet changes when there's another detour, or anything new about one. The
// data for the map has all of that, and it's long, so this is only its hash.
func (c mapCard) PastSet() string {
	h := fnv.New64a()
	for _, d := range c.Past {
		data, err := json.Marshal(d.Map.Data)
		if err != nil {
			panic(err) // Only plain fields.
		}
		fmt.Fprint(h, d.ID, d.When, d.Going, d.Map.StepSet, string(data))
	}
	return strconv.FormatUint(h.Sum64(), 36)
}
