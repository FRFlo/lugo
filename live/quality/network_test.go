package quality

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func newNetworkFixture(t *testing.T, target string) (*live.Env, context.CancelFunc) {
	t.Helper()
	env, _ := testEnv(t, &fakeCompanion{})
	env.Config.Server.Address = target
	ctx, cancel := context.WithCancel(context.Background())
	env.Context = ctx
	t.Cleanup(cancel)
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	return env, cancel
}

func callNet(env *live.Env, action, args string) (map[string]any, error) {
	result, err := env.Registry.Call(context.Background(), action, json.RawMessage(args))
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(result)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out, nil
}

func TestRegisterMarksNetworkActionsLocal(t *testing.T) {
	env, _ := newNetworkFixture(t, "127.0.0.1:30120")
	for _, a := range env.Registry.Actions() {
		if got := len(a.Name) > 8 && a.Name[:8] == "network."; got != a.Local {
			t.Errorf("%s: Local = %v", a.Name, a.Local)
		}
	}
	if len(env.Registry.Actions()) != 11 {
		t.Errorf("%d actions", len(env.Registry.Actions()))
	}
}

func TestNetworkLifecycle(t *testing.T) {
	echo := udpEcho(t)
	env, _ := newNetworkFixture(t, echo.LocalAddr().String())
	out, err := callNet(env, "network.start", `{"latencyMs":40,"up":{"latencyMs":10,"lossPercent":0}}`)
	if err != nil {
		t.Fatal(err)
	}
	address := out["address"].(string)
	if out["up"].(map[string]any)["latencyMs"].(float64) != 10 || out["down"].(map[string]any)["latencyMs"].(float64) != 40 {
		t.Errorf("per-direction conditions: %v", out)
	}
	if _, err := callNet(env, "network.start", `{}`); live.AsError(err).Code != live.CodeInvalid {
		t.Errorf("second start: %v", err)
	}
	if _, err := callNet(env, "network.set", `{"lossPercent":101}`); live.AsError(err).Code != live.CodeInvalid {
		t.Errorf("invalid set: %v", err)
	}
	if _, err := callNet(env, "network.set", `{"bandwidthKbps":64}`); err != nil {
		t.Fatal(err)
	}
	status, _ := callNet(env, "network.status", `{}`)
	relay := status["relay"].(map[string]any)
	if status["running"] != true || relay["up"].(map[string]any)["bandwidthKbps"].(float64) != 64 || relay["up"].(map[string]any)["latencyMs"] != nil {
		t.Errorf("set replaces every condition: %v", status)
	}
	if _, err := callNet(env, "network.cut", `{"seconds":301}`); err == nil {
		t.Error("cut bound")
	}
	if _, err := callNet(env, "network.cut", `{"seconds":5}`); err != nil {
		t.Fatal(err)
	}
	status, _ = callNet(env, "network.status", `{}`)
	if status["relay"].(map[string]any)["cutRemainingSeconds"].(float64) <= 0 {
		t.Errorf("cut not running: %v", status)
	}
	if _, err := callNet(env, "network.stop", `{}`); err != nil {
		t.Fatal(err)
	}
	if status, _ = callNet(env, "network.status", `{}`); status["running"] != false {
		t.Errorf("status = %v", status)
	}
	if _, err := net.Listen("tcp", address); err != nil {
		t.Errorf("the port must be released: %v", err)
	}
	if _, err := callNet(env, "network.stop", `{}`); live.AsError(err).Code != live.CodeNotFound {
		t.Errorf("stop twice: %v", err)
	}
}

func TestNetworkNeedsAConfiguredServer(t *testing.T) {
	env, _ := newNetworkFixture(t, "")
	if _, err := callNet(env, "network.start", `{}`); live.AsError(err).Code != live.CodeNotConfigured {
		t.Errorf("err = %v", err)
	}
	if _, err := callNet(env, "network.set", `{}`); live.AsError(err).Code != live.CodeNotFound {
		t.Errorf("err = %v", err)
	}
}

func TestEmergencyStopRestoresConditionsWithoutDroppingTheRelay(t *testing.T) {
	echo := udpEcho(t)
	env, cancel := newNetworkFixture(t, echo.LocalAddr().String())
	out, err := callNet(env, "network.start", `{"lossPercent":100}`)
	if err != nil {
		t.Fatal(err)
	}
	address := out["address"].(string)
	addr, _ := net.ResolveUDPAddr("udp", address)
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, _, ok := roundTrip(conn, "lost", 200*time.Millisecond); ok {
		t.Fatal("conditions not applied")
	}
	env.Registry.Stop("test")
	if got, _, ok := roundTrip(conn, "normal", time.Second); !ok || got != "normal" {
		t.Errorf("after the stop the relay must forward normally: %q %v", got, ok)
	}
	if _, err := callNet(env, "network.status", `{}`); err != nil {
		t.Errorf("status stays available: %v", err)
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		l, err := net.Listen("tcp", address)
		if err == nil {
			l.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the relay must end with the context: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
