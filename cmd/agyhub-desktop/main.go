package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"agyhub/internal/config"
	"agyhub/internal/desktop"
	webassets "agyhub/web"
)

func main() {
	dataDir := flag.String("data-dir", "", "Directory for persistent desktop config and local SQLite data")
	showVersion := flag.Bool("version", false, "Print version information")
	exportIcon := flag.String("export-icon", "", "Write embedded PNG app icon to path and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("agyhub-desktop %s\n", config.Version)
		return
	}
	if *exportIcon != "" {
		if err := os.WriteFile(*exportIcon, desktop.AppIconPNG(), 0o644); err != nil {
			log.Fatalf("export icon failed: %v", err)
		}
		return
	}

	if err := desktop.RunApp(*dataDir, webassets.DistFS()); err != nil {
		log.Fatalf("agyhub-desktop error: %v", err)
	}
}
