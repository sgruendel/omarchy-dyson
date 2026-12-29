package dyson

import (
	"encoding/json/v2"
	"maps"
	"slices"
	"testing"
)

func apply(t *testing.T, s *State, payload string) Change {
	t.Helper()
	change, err := s.Apply([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	return change
}

func is(n *int, want int) bool { return n != nil && *n == want }

// The messages are shaped like those recorded on a real HJ10.
func TestStateFollowsMessages(t *testing.T) {
	var s State
	if s.Known() {
		t.Fatal("known before any message")
	}
	apply(t, &s, `{"msg":"CURRENT-STATE","mode-reason":"PUI","rssi":"-38","product-state":{"auto":"ON","cflr":"0100","cflt":"CARF","fnsp":"AUTO","fnst":"FAN","fpwr":"ON","hflr":"0097","hflt":"EHEP","nmod":"OFF","sltm":"OFF"},"scheduler":{"srsc":"0000000000000000"}}`)
	if !s.Known() || !s.On() || !s.Auto() || s.Night() || !s.Running() || s.Speed() != nil || s.ManualSpeed() != 0 {
		t.Fatalf("unexpected state: %+v", s)
	}
	if !is(s.HEPAFilter(), 97) || !is(s.CarbonFilter(), 100) {
		t.Fatal("filter life not read")
	}
	apply(t, &s, `{"msg":"STATE-CHANGE","product-state":{"auto":["ON","OFF"],"fnsp":["AUTO","0005"],"nmod":["OFF","ON"]}}`)
	if s.Auto() || !is(s.Speed(), 5) || !s.Night() || !s.On() {
		t.Fatalf("change not applied: %+v", s)
	}
	apply(t, &s, `{"msg":"STATE-CHANGE","product-state":{"auto":["OFF","ON"],"fnsp":["0005","AUTO"]}}`)
	if s.Speed() != nil || s.ManualSpeed() != 5 {
		t.Fatal("the manual speed should survive auto mode")
	}
	if apply(t, &s, `{"msg":"STATE-CHANGE","product-state":{}}`) != Nothing {
		t.Fatal("an empty change is not a change")
	}
}

func TestSensorsPreferRawValuesAndTolerateMissingOnes(t *testing.T) {
	var s State
	apply(t, &s, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"p10r":"0004","p25r":"0003","pm10":"0002","pm25":"0009"}}`)
	if !is(s.PM25(), 3) || !is(s.PM10(), 4) {
		t.Fatal("raw values not preferred")
	}
	apply(t, &s, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"p10r":"INIT","p25r":"OFF","pm10":"INIT","pm25":"OFF"}}`)
	if s.PM25() != nil || s.PM10() != nil {
		t.Fatal("a sensor that is off has no value")
	}
	apply(t, &s, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"pm10":"0002","pm25":"0009"}}`)
	apply(t, &s, `{"msg":"ENVIRONMENTAL-CURRENT-SENSOR-DATA","data":{"pm10":"0003"}}`)
	if s.PM25() != nil || !is(s.PM10(), 3) {
		t.Fatal("an earlier reading was kept as a new one")
	}
}

func TestFaults(t *testing.T) {
	var s State
	apply(t, &s, `{"msg":"CURRENT-FAULTS","product-errors":{"amf5":"OK"},"product-warnings":{"fltr":"FAIL"},"module-errors":{"szme":"FAIL"},"module-warnings":{"srnk":"OK"}}`)
	if !slices.Equal(s.Faults(), []string{"fltr", "szme"}) {
		t.Fatalf("faults = %v", s.Faults())
	}
	apply(t, &s, `{"msg":"FAULTS-CHANGE","product-warnings":{"fltr":["FAIL","OK"]}}`)
	if !slices.Equal(s.Faults(), []string{"szme"}) {
		t.Fatalf("faults after change = %v", s.Faults())
	}
}

func TestUnexpectedMessages(t *testing.T) {
	var s State
	if _, err := s.Apply([]byte(`not json`)); err == nil {
		t.Fatal("malformed payload accepted")
	}
	if apply(t, &s, `{"msg":"SOMETHING-NEW","x":[1,2]}`) != Nothing {
		t.Fatal("unknown message changed the state")
	}
	apply(t, &s, `{"msg":"CURRENT-STATE","product-state":{"fpwr":7,"auto":null,"nmod":["ON"]}}`)
	if s.Known() {
		t.Fatal("values of the wrong type accepted")
	}
}

func TestSettingsPayload(t *testing.T) {
	for _, speed := range []int{0, 11, -1} {
		if _, err := Speed(speed); err == nil {
			t.Errorf("speed %d accepted", speed)
		}
	}
	settings, err := Speed(10)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := settingsPayload(settings)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Msg    string            `json:"msg"`
		Reason string            `json:"mode-reason"`
		Data   map[string]string `json:"data"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Msg != "STATE-SET" || got.Reason != "LAPP" || got.Data["fnsp"] != "0010" || got.Data["auto"] != "OFF" || got.Data["fpwr"] != "ON" {
		t.Fatalf("payload = %s", payload)
	}
}

func TestSettingsUseTheAppsValues(t *testing.T) {
	for name, test := range map[string]struct{ got, want Settings }{
		"on":        {Power(true), Settings{"fpwr": "ON"}},
		"off":       {Power(false), Settings{"fpwr": "OFF"}},
		"night on":  {Night(true), Settings{"nmod": "ON"}},
		"night off": {Night(false), Settings{"nmod": "OFF"}},
		"auto":      {Auto(), Settings{"fpwr": "ON", "auto": "ON"}},
	} {
		if !maps.Equal(test.got, test.want) {
			t.Errorf("%s = %v, want %v", name, test.got, test.want)
		}
	}
}

func TestFilterLifeStaysWithinPercent(t *testing.T) {
	var s State
	apply(t, &s, `{"msg":"CURRENT-STATE","product-state":{"fpwr":"ON","hflr":"0120","cflr":"INV"}}`)
	if !is(s.HEPAFilter(), 100) || s.CarbonFilter() != nil {
		t.Fatalf("filters = %v, %v", s.HEPAFilter(), s.CarbonFilter())
	}
}
