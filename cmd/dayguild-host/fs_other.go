//go:build !linux

package main

import "os"

func privateRuntime(os.FileInfo) bool { return false }
