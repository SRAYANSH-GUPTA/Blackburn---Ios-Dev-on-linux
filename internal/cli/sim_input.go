package cli

import (
	"context"
	"math"
	"strconv"
	"strings"
)

func (a *App) simInteractive(s *Session, args []string) error {
	op, values := args[0], args[1:]
	var input []string
	if op == "touch" {
		if len(values) != 2 {
			return fail("INVALID_ARGUMENT", "usage: sim touch X Y (logical points)", 2)
		}
		input = []string{"press"}
		for _, value := range values {
			n, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
				return fail("INVALID_ARGUMENT", "invalid input coordinates", 2)
			}
			input = append(input, strconv.FormatFloat(n, 'f', 3, 64))
		}
	} else {
		if len(values) != 1 || values[0] == "" {
			return fail("INVALID_ARGUMENT", "usage: sim "+op+" VALUE", 2)
		}
		value := values[0]
		switch op {
		case "tap":
			if len(value) > 1024 || strings.HasPrefix(value, "-") {
				return fail("INVALID_ARGUMENT", "invalid tap target", 2)
			}
			input = []string{"click", value}
		case "text":
			if len(value) > 4096 {
				return fail("INVALID_ARGUMENT", "text must contain 1–4096 bytes", 2)
			}
			input = []string{"type", value}
		case "key":
			switch strings.ToLower(value) {
			case "home":
				input = []string{"home"}
			case "enter", "return":
				input = []string{"type", "\n"}
			case "backspace":
				input = []string{"type", "\b"}
			case "tab":
				input = []string{"type", "\t"}
			default:
				if len(value) > 64 || len([]rune(value)) != 1 {
					return fail("INVALID_ARGUMENT", "unsupported simulator key "+value, 2)
				}
				input = []string{"type", value}
			}
		}
	}
	if s.Endpoint.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "direct iOS provider unavailable", 3)
	}
	if s.DeviceFor("") == "" || s.Stage == "STOPPED" {
		return fail("SIMULATOR_REQUIRED", "no leased simulator; run blackburn sim up first", 3)
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	_, err := a.simPool(ctx, s, "", append([]string{"agent-device"}, input...)...)
	return err
}
