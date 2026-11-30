package controller_test

import (
	"testing"
	"time"

	"chat/store"
)

func TestFarmAutoAPI(t *testing.T) {
	e := newEnv(t)
	clk := e.clock(time.Date(2026, 11, 24, 18, 0, 0, 0, time.UTC))
	e.st.SetRand(func() float64 { return 0.9 })
	alice := e.register("alice", "Alice")

	if code, v := e.farm("POST", "/api/farm/auto", alice.Token, map[string]any{"buy_feed": true}); code != 400 ||
		v.Error != store.ErrFarmNothingAuto.Error() {
		t.Fatalf("nothing: %d %q", code, v.Error)
	}

	var raw map[string]any
	if code := e.do("POST", "/api/farm/plant", alice.Token, map[string]any{"all": true, "crop": "rau_muong"}, &raw); code != 200 {
		t.Fatalf("plant all: %d %v", code, raw)
	}
	if g, _ := raw["gained"].(map[string]any); g == nil || g["planted"] != float64(6) {
		t.Fatalf("plant all gained: %v", raw["gained"])
	}
	if code, v := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"all": true, "crop": "rau_muong"}); code != 400 ||
		v.Error != store.ErrFarmNoEmptyPlot.Error() {
		t.Fatalf("plant all full: %d %q", code, v.Error)
	}
	if code, v := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"crop": "rau_muong"}); code != 400 {
		t.Fatalf("plant without plot: %d %q", code, v.Error)
	}

	clk.advance(15 * time.Minute)
	raw = nil
	code := e.do("POST", "/api/farm/auto", alice.Token,
		map[string]any{"crop": "rau_muong", "buy_feed": true}, &raw)
	if code != 200 {
		t.Fatalf("auto: %d %v", code, raw)
	}
	g, _ := raw["gained"].(map[string]any)
	a, _ := g["auto"].(map[string]any)
	if a == nil || a["harvested"] != float64(6) || a["planted"] != float64(6) || a["spent"] != float64(60) ||
		keys(a) != "bugs,collected,crafted,delivered,earned,fed,fruits,harvested,planted,skipped,spent,watered" {
		t.Fatalf("auto report: %v", g)
	}

	if code := e.do("PUT", "/api/farm/auto", alice.Token,
		map[string]any{"on": true, "crop": "rau_muong", "sell": true}, nil); code != 204 {
		t.Fatalf("save: %d", code)
	}
	if code := e.do("PUT", "/api/farm/auto", alice.Token, map[string]any{"crop": "khong_co"}, nil); code != 400 {
		t.Fatalf("save bad crop: %d", code)
	}
}

func TestFarmWaterAllAPI(t *testing.T) {
	e := newEnv(t)
	e.clock(time.Date(2026, 11, 24, 18, 0, 0, 0, time.UTC))
	e.st.SetRand(func() float64 { return 0.9 })
	alice := e.register("alice", "Alice")
	bob := e.register("bob", "Bob")

	if code, v := e.farm("POST", "/api/farm/water", alice.Token, map[string]any{"all": true}); code != 400 ||
		v.Error != store.ErrFarmNothingWater.Error() {
		t.Fatalf("nothing: %d %q", code, v.Error)
	}
	if code, _ := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"plot": 0, "crop": "rau_muong"}); code != 200 {
		t.Fatalf("plant: %d", code)
	}
	if code, v := e.farm("POST", "/api/farm/water", alice.Token, map[string]any{"all": true, "user_id": bob.User.ID}); code != 400 ||
		v.Error != store.ErrFarmWaterAllOwn.Error() {
		t.Fatalf("neighbour: %d %q", code, v.Error)
	}
	var raw map[string]any
	if code := e.do("POST", "/api/farm/water", alice.Token, map[string]any{"all": true}, &raw); code != 200 {
		t.Fatalf("water all: %d %v", code, raw)
	}
	if g, _ := raw["gained"].(map[string]any); g == nil || g["watered"] != float64(1) {
		t.Fatalf("gained: %v", raw["gained"])
	}
	// đường cũ {user_id, plot} giữ nguyên
	if code, _ := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"plot": 1, "crop": "rau_muong"}); code != 200 {
		t.Fatalf("plant 1: %d", code)
	}
	if code, _ := e.farm("POST", "/api/farm/water", bob.Token, map[string]any{"user_id": alice.User.ID, "plot": 1}); code != 200 {
		t.Fatalf("single water: %d", code)
	}
}

func TestFarmBugAllAPI(t *testing.T) {
	e := newEnv(t)
	e.clock(time.Date(2026, 11, 24, 18, 0, 0, 0, time.UTC))
	e.st.SetRand(func() float64 { return 0.1 }) // mọi vụ đều có sâu
	alice := e.register("alice", "Alice")
	bob := e.register("bob", "Bob")

	if code, v := e.farm("POST", "/api/farm/bug", alice.Token, map[string]any{"all": true}); code != 400 ||
		v.Error != store.ErrFarmNothingBug.Error() {
		t.Fatalf("nothing: %d %q", code, v.Error)
	}
	if code, _ := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"plot": 0, "crop": "rau_muong"}); code != 200 {
		t.Fatalf("plant: %d", code)
	}
	e.clock(time.Date(2026, 11, 24, 18, 3, 0, 0, time.UTC)) // 60%: sâu lộ ra
	if code, v := e.farm("POST", "/api/farm/bug", alice.Token, map[string]any{"all": true, "user_id": bob.User.ID}); code != 400 ||
		v.Error != store.ErrFarmBugAllOwn.Error() {
		t.Fatalf("neighbour: %d %q", code, v.Error)
	}
	var raw map[string]any
	if code := e.do("POST", "/api/farm/bug", alice.Token, map[string]any{"all": true}, &raw); code != 200 {
		t.Fatalf("bug all: %d %v", code, raw)
	}
	if g, _ := raw["gained"].(map[string]any); g == nil || g["bugs"] != float64(1) {
		t.Fatalf("gained: %v", raw["gained"])
	}
	// đường cũ {user_id, plot} giữ nguyên
	if code, _ := e.farm("POST", "/api/farm/plant", alice.Token, map[string]any{"plot": 1, "crop": "rau_muong"}); code != 200 {
		t.Fatalf("plant 1: %d", code)
	}
	e.clock(time.Date(2026, 11, 24, 18, 6, 0, 0, time.UTC))
	if code, _ := e.farm("POST", "/api/farm/bug", bob.Token, map[string]any{"user_id": alice.User.ID, "plot": 1}); code != 200 {
		t.Fatalf("single bug: %d", code)
	}
}
