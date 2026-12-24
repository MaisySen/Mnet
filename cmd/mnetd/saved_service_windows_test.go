package main

import (
	"fmt"
	"slices"
)

const savedServiceState = `C:\MnetState`

// checkSavedService makes what this system would save of a service.
func checkSavedService(o options) error {
	args, err := serviceArgs(o)
	if err == nil && !slices.Contains(args, savedServiceState) {
		return fmt.Errorf("the service does not get its state folder: %q", args)
	}
	return err
}
