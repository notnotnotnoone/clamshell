package main

import "os/exec"

func runShut() error {
	return exec.Command("shutdown", "/h").Run()
}
