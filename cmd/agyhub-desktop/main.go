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
	attachParentConsole()

	dataDir := flag.String("data-dir", "", "Directory for persistent desktop config and local SQLite data")
	showVersion := flag.Bool("version", false, "Print version information")
	exportIcon := flag.String("export-icon", "", "Write embedded PNG app icon to path and exit")
	showConsole := flag.Bool("console", false, "Show console window for debug logs on Windows")
	flag.Parse()

	if *showConsole {
		ensureConsole()
		log.Printf("[desktop] console debug logging enabled (version=%s)", config.Version)
	}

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
