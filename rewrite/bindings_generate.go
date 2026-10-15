//go:build bindings

package main

import (
	"fmt"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"os"
)

// Wails reflects the API only. Never open databases, bind LAN ports, touch user
// data or initialize automatic jobs while generating frontend bindings.
func bindingsOnly() bool {
	if e := wails.Run(&options.App{Bind: []interface{}{&App{}}}); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	return true
}
