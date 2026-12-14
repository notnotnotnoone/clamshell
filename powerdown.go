package main

import (
	"errors"
	"fmt"
)

type powerStep struct {
	name string
	run  func() error
}

// powerDown runs steps in order until one succeeds. Each failure is reported
// before the next step runs, while the machine is still awake and online.
func powerDown(steps []powerStep, report func(string)) error {
	var errs []error
	for _, s := range steps {
		err := s.run()
		if err == nil {
			return nil
		}
		err = fmt.Errorf("%s: %w", s.name, err)
		report("critical battery: " + err.Error())
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
