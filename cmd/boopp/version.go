package main

var version = "dev"

func init() {
	// Read version so the linker retains the value set by release builds.
	if version == "" {
		panic("boopp build version is empty")
	}
}
