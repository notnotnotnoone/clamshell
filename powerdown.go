package main

import (
	"errors"
	"fmt"
)

type powerStep struct {
	name string
	run  func() error
}

// errScreenOffOnly is how the display step ends when it worked: better than
// nothing, but the machine is not asleep yet.
var errScreenOffOnly = errors.New("the screen was turned off, Windows sleeps on its own timer")

// powerDown runs steps in order until one succeeds. Each failure is reported
// before the next step runs, while the machine is still awake and online.
// Ending with only the screen off is reported too, but is not an error.
func powerDown(steps []powerStep, report func(string)) error {
	var errs []error
	for _, s := range steps {
		err := s.run()
		if err == nil {
			return nil
		}
		err = fmt.Errorf("%s: %w", s.name, err)
		report(err.Error())
		if errors.Is(err, errScreenOffOnly) {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
