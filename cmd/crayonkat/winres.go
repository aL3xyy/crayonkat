package main

// The icon, the name in the Task Manager and sharp text on zoomed screens are
// in the two .syso files. Go builds those into the Windows program on its own.
// Run "go generate ./cmd/crayonkat" after a change in winres/.
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64
