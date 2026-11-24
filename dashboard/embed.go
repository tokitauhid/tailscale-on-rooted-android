package main

import "embed"

// WebFS holds the static dashboard frontend assets embedded into the binary.
//
//go:embed web/*
var WebFS embed.FS
