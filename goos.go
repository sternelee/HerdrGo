package main

import "runtime"

// goosIsApple says whether the platform's modifier is Command; iOS and
// watchOS/tvOS build as darwin too for Go's runtime.
func goosIsApple() bool { return runtime.GOOS == "darwin" }
