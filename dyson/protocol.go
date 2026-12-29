// Package dyson speaks the local MQTT protocol of the Dyson HushJet Purifier
// Compact (HJ10, product type 897). docs/protocol.md lists where the message
// formats come from.
package dyson

import (
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"
)

const (
	// ProductType is the HJ10's code and the root of its MQTT topics.
	ProductType = "897"
	// Port is plain MQTT; the purifier offers no TLS on the LAN.
	Port = 1883

	MinSpeed = 1
	MaxSpeed = 10
)

// Request asks the purifier to publish something it does not push by itself.
type Request string

const (
	RequestState   Request = "REQUEST-CURRENT-STATE"
	RequestSensors Request = "REQUEST-PRODUCT-ENVIRONMENT-CURRENT-SENSOR-DATA"
	RequestFaults  Request = "REQUEST-CURRENT-FAULTS"
)

var serialPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)

// ValidSerial guards the places a serial ends up in: MQTT topics, a host name
// and keyring attributes.
func ValidSerial(serial string) bool { return serialPattern.MatchString(serial) }

func commandTopic(serial string) string { return ProductType + "/" + serial + "/command" }

// statusTopics are subscribed by name because the purifier refuses wildcards.
func statusTopics(serial string) []string {
	root := ProductType + "/" + serial + "/status/"
	return []string{root + "current", root + "faults"}
}

// Settings are product-state keys written with STATE-SET.
type Settings map[string]string

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}

func Power(on bool) Settings { return Settings{"fpwr": onOff(on)} }
func Night(on bool) Settings { return Settings{"nmod": onOff(on)} }
func Auto() Settings         { return Settings{"fpwr": "ON", "auto": "ON"} }

// Speed selects a manual speed, which also turns the fan on and leaves auto.
func Speed(speed int) (Settings, error) {
	if speed < MinSpeed || speed > MaxSpeed {
		return nil, fmt.Errorf("speed %d is out of range", speed)
	}
	return Settings{"fpwr": "ON", "auto": "OFF", "fnsp": fmt.Sprintf("%04d", speed)}, nil
}

func timestamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

func requestPayload(r Request) ([]byte, error) {
	return json.Marshal(map[string]string{"msg": string(r), "time": timestamp()})
}

func settingsPayload(s Settings) ([]byte, error) {
	return json.Marshal(struct {
		Msg    string   `json:"msg"`
		Time   string   `json:"time"`
		Reason string   `json:"mode-reason"`
		Data   Settings `json:"data"`
	}{"STATE-SET", timestamp(), "LAPP", s})
}

// Change says which part of the state a message updated.
type Change int

const (
	Nothing Change = iota
	Product
	Sensors
	Faults
)

// State is what the purifier has reported so far.
type State struct {
	product     map[string]string
	sensors     map[string]string
	faults      []string
	manualSpeed int
}

// Apply folds in one message. Unknown messages are ignored, so new firmware
// can add some without breaking anything.
func (s *State) Apply(payload []byte) (Change, error) {
	var message struct {
		Msg             string         `json:"msg"`
		ProductState    map[string]any `json:"product-state"`
		Data            map[string]any `json:"data"`
		ProductErrors   map[string]any `json:"product-errors"`
		ProductWarnings map[string]any `json:"product-warnings"`
		ModuleErrors    map[string]any `json:"module-errors"`
		ModuleWarnings  map[string]any `json:"module-warnings"`
	}
	if err := json.Unmarshal(payload, &message); err != nil {
		return Nothing, fmt.Errorf("decode purifier message: %w", err)
	}
	switch message.Msg {
	case "CURRENT-STATE", "STATE-CHANGE":
		if len(message.ProductState) == 0 {
			return Nothing, nil // The purifier also sends empty changes.
		}
		merge(&s.product, message.ProductState)
		if speed := number(s.product["fnsp"]); speed != nil {
			s.manualSpeed = *speed
		}
		return Product, nil
	case "ENVIRONMENTAL-CURRENT-SENSOR-DATA":
		s.sensors = nil // Always complete, so what is missing has no reading.
		merge(&s.sensors, message.Data)
		return Sensors, nil
	case "CURRENT-FAULTS", "FAULTS-CHANGE":
		faults := map[string]string{}
		if message.Msg == "FAULTS-CHANGE" {
			for _, name := range s.faults {
				faults[name] = "FAIL"
			}
		}
		for _, group := range []map[string]any{
			message.ProductErrors, message.ProductWarnings, message.ModuleErrors, message.ModuleWarnings,
		} {
			merge(&faults, group)
		}
		s.faults = nil
		for name, value := range faults {
			if value != "OK" {
				s.faults = append(s.faults, name)
			}
		}
		slices.Sort(s.faults)
		return Faults, nil
	}
	return Nothing, nil
}

// merge copies string values. Changes arrive as [previous, current] pairs.
func merge(target *map[string]string, values map[string]any) {
	if *target == nil {
		*target = map[string]string{}
	}
	for key, value := range values {
		if pair, ok := value.([]any); ok && len(pair) == 2 {
			value = pair[1]
		}
		if text, ok := value.(string); ok {
			(*target)[key] = text
		}
	}
}

// Known reports whether the purifier has sent its product state yet.
func (s *State) Known() bool { return s.product["fpwr"] != "" }

func (s *State) On() bool      { return s.product["fpwr"] == "ON" }
func (s *State) Running() bool { return s.product["fnst"] == "FAN" }
func (s *State) Auto() bool    { return s.product["auto"] == "ON" }
func (s *State) Night() bool   { return s.product["nmod"] == "ON" }

// Speed is nil in auto mode, where the purifier keeps its choice to itself.
func (s *State) Speed() *int { return number(s.product["fnsp"]) }

// ManualSpeed is the last speed somebody chose, or 0 if none was seen.
func (s *State) ManualSpeed() int { return s.manualSpeed }

func (s *State) HEPAFilter() *int   { return percent(s.product["hflr"]) }
func (s *State) CarbonFilter() *int { return percent(s.product["cflr"]) }
func (s *State) PM25() *int         { return firstNumber(s.sensors["p25r"], s.sensors["pm25"]) }
func (s *State) PM10() *int         { return firstNumber(s.sensors["p10r"], s.sensors["pm10"]) }

// Faults lists the codes of everything not reported as OK, sorted.
func (s *State) Faults() []string { return slices.Clone(s.faults) }

// number reads "0003" as 3 and AUTO, OFF, INIT or a missing value as nil.
func number(value string) *int {
	n, err := strconv.ParseUint(value, 10, 16)
	if err != nil {
		return nil
	}
	return new(int(n))
}

func firstNumber(values ...string) *int {
	for _, value := range values {
		if n := number(value); n != nil {
			return n
		}
	}
	return nil
}

func percent(value string) *int {
	n := number(value)
	if n != nil && *n > 100 {
		*n = 100
	}
	return n
}
