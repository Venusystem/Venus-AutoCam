package main

import (
	"context"
	"flag"
	"github.com/Venusystem/venus-guard/internal/edge"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/service"
	"log"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	path := flag.String("config", "agent.local.json", "configuration path")
	tokenFile := flag.String("token-file", "", "ACL-protected token file (service)")
	flag.Parse()
	var c model.Config
	var p []model.Profile
	if e := model.Load(*path, &c); e != nil {
		log.Fatal(e)
	}
	base := filepath.Dir(*path)
	if !filepath.IsAbs(c.ProfilesFile) {
		c.ProfilesFile = filepath.Join(base, c.ProfilesFile)
	}
	if !filepath.IsAbs(c.Database) {
		c.Database = filepath.Join(base, c.Database)
	}
	if e := model.Load(c.ProfilesFile, &p); e != nil {
		log.Fatal(e)
	}
	if e := model.Validate(c, p); e != nil {
		log.Fatal(e)
	}
	token := os.Getenv("VENUS_AGENT_TOKEN")
	if *tokenFile != "" {
		b, e := os.ReadFile(*tokenFile)
		if e != nil {
			log.Fatal("cannot read agent token")
		}
		token = strings.TrimSpace(string(b))
	}
	if e := service.Run(func(ctx context.Context) error { return edge.Run(ctx, c, p, token) }); e != nil {
		log.Fatal(e)
	}
}
