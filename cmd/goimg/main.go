package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/cozykun/goimg"
)

func main() {
	protocol := flag.String("protocol", "auto", "render protocol: auto|sixel|kitty|iterm2|halfblock")
	flag.Parse()

	cfg := goimg.Config{Protocol: goimg.Protocol(*protocol)}
	p := goimg.New(cfg)

	args := flag.Args()
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "Usage: %s [--protocol auto|sixel|kitty|iterm2|halfblock] <path|url|data-url>\n", os.Args[0])
		fmt.Fprintln(os.Stderr, "No input provided; displaying test pattern.")
		if err := p.RenderTestPattern(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	ref := args[0]
	if err := p.View(ref); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
