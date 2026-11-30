package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/depfile"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

const defaultShutdownTimeout = 30 * time.Second

type cliOptions struct{ path, name, version, resume string }

func parseArgs(args []string) (cliOptions, error) {
	var o cliOptions
	fs := flag.NewFlagSet("auditor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.name, "package", "", "npm package name")
	fs.StringVar(&o.version, "version", "", "exact npm version")
	fs.StringVar(&o.resume, "resume", "", "persisted scan ID")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 1 {
		return o, errors.New("expected one package.json path")
	}
	if fs.NArg() == 1 {
		o.path = fs.Arg(0)
	}
	modes := 0
	if o.path != "" {
		modes++
	}
	if o.resume != "" {
		modes++
	}
	if o.name != "" || o.version != "" {
		modes++
		if o.name == "" || o.version == "" {
			return o, errors.New("--package and --version are required together")
		}
	}
	if modes != 1 {
		return o, errors.New("usage: auditor <package.json> | --package <name> --version <exact-version> | --resume <scan-id>")
	}
	return o, nil
}

func main() {
	if err := runCLI(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func runCLI(args []string) error {
	options, err := parseArgs(args)
	if err != nil {
		return err
	}
	timeout, err := shutdownTimeoutFromEnv()
	if err != nil {
		return err
	}
	var request scan.Request
	if options.resume == "" {
		if options.path != "" {
			manifest, err := depfile.ParsePackageJSONFile(options.path, true)
			if err != nil {
				return err
			}
			request = scan.Request{Name: rootNameFromFile(options.path), Local: true}
			for _, d := range manifest.Dependencies {
				request.Dependencies = append(request.Dependencies, scan.Dependency{Name: d.Name, Range: d.VersionRange, Kind: d.Kind})
			}
		} else {
			request = scan.Request{Name: options.name, Version: options.version}
		}
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required (see .env.example)")
	}
	setupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := pgxpool.New(setupCtx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Ping(setupCtx); err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	repo := scan.NewRepository(db)
	id := options.resume
	if id == "" {
		id, err = repo.Create(setupCtx, request)
		if err != nil {
			return err
		}
	}
	fmt.Printf("Scan: %s\nResume: auditor --resume %s\n", id, id)
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = repo.Run(signalCtx, id, auditor.NewNpmClient(), scan.RunOptions{ShutdownTimeout: timeout}); err != nil {
		return err
	}
	reportCtx, cancelReport := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelReport()
	status, err := repo.Status(reportCtx, id)
	if err != nil {
		return err
	}
	graph, err := repo.Graph(reportCtx, id)
	if err != nil {
		return err
	}
	fmt.Printf("Traversal status: %s (pending=%d, running=%d, exhausted=%d)\nSecurity: not evaluated (M1)\n", status.State, status.Pending, status.Running, status.DeadLettered)
	packages := auditor.NewPackageStore()
	edges := auditor.NewEdgeStore()
	policy := auditor.LicensePolicy{}
	for _, n := range graph.Nodes {
		if n.Ecosystem == "local" {
			continue
		}
		packages.Add(auditor.Package{Name: n.Name, Version: n.Version, License: n.Metadata.License, Verdict: policy.Check(n.Metadata)})
	}
	for _, e := range graph.Edges {
		edges.Add(auditor.DependencyEdge{FromName: e.FromName, FromVersion: e.FromVersion, ToName: e.ToName, ToVersion: e.ToVersion, DeclaredRange: e.DeclaredRange, Kind: e.Kind})
	}
	root := status.RootName
	if !status.LocalRoot {
		root += "@" + status.RequestedVersion
	}
	fmt.Print(auditor.GenerateReport(packages, edges, root).Summary)
	for _, u := range graph.Unresolved {
		fmt.Printf("Unresolved: %s@%s (%s): %s\n", u.Name, u.DeclaredRange, u.Kind, u.Reason)
	}
	if status.State == "partial" || status.State == "failed" {
		return fmt.Errorf("scan %s: %s traversal; see unresolved dependencies", id, status.State)
	}
	return nil
}

func shutdownTimeoutFromEnv() (time.Duration, error) {
	value := os.Getenv("SHUTDOWN_TIMEOUT")
	if value == "" {
		return defaultShutdownTimeout, nil
	}
	timeout, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("SHUTDOWN_TIMEOUT %q is not a valid duration: %w", value, err)
	}
	if timeout <= 0 {
		return 0, fmt.Errorf("SHUTDOWN_TIMEOUT must be positive, got %q", value)
	}
	return timeout, nil
}
func rootNameFromFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return path
	}
	defer f.Close()
	var pkg struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(f).Decode(&pkg); err != nil || pkg.Name == "" {
		return path
	}
	return pkg.Name
}
