package wallclient

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/arran4/wall/internal/wallscenario"
)

// ScenarioList is a subcommand `wall scenario list` -- List embedded executable scenarios.
func ScenarioList() error {
	names, e := wallscenario.Names()
	if e != nil {
		return e
	}
	for _, name := range names {
		fmt.Println(name)
	}
	return nil
}

// ScenarioShow is a subcommand `wall scenario show` -- Show the scenario description and named operations.
// Flags:
//
//	scenario: @1 Embedded name or external scenario file/directory
func ScenarioShow(scenario string) error {
	s, e := wallscenario.Load(scenario, time.Now())
	if e != nil {
		return e
	}
	fmt.Printf("%s\n\nScenario: %s\n", s.Description, s.Name)
	for _, event := range s.Events {
		fmt.Printf("%s  %s\n", event.File, event.Fields["Op"])
	}
	return nil
}

// ScenarioValidate is a subcommand `wall scenario validate` -- Validate and replay in a disposable store.
// Flags:
//
//	anchor: --anchor RFC3339 clock for relative events (default current time)
//	scenario: @1 Embedded name or external scenario file/directory
func ScenarioValidate(anchor, scenario string) error {
	s, e := loadScenario(anchor, scenario)
	if e != nil {
		return e
	}
	if e = wallscenario.Validate(s); e != nil {
		return e
	}
	fmt.Printf("PASS %s (%d events)\n", s.Name, len(s.Events))
	return nil
}

// ScenarioApply is a subcommand `wall scenario apply` -- Create a new private demo data directory.
// Flags:
//
//	dataDir: --data-dir Explicit new directory; must not already exist
//	anchor: --anchor RFC3339 clock for relative events (default current time)
//	scenario: @1 Embedded name or external scenario file/directory
func ScenarioApply(dataDir, anchor, scenario string) error {
	s, e := loadScenario(anchor, scenario)
	if e != nil {
		return e
	}
	m, e := wallscenario.Apply(s, dataDir)
	if e != nil {
		return e
	}
	fmt.Printf("Scenario %s applied. Private generated credentials and named cards: %s\n", s.Name, m)
	return nil
}

// ScenarioServe is a subcommand `wall scenario serve` -- Serve a disposable, populated loopback instance.
// Flags:
//
//	listen: --listen Loopback address (default localhost:8081; :0 chooses a free port)
//	anchor: --anchor RFC3339 clock for relative events (default current time)
//	scenario: @1 Embedded name or external scenario file/directory
func ScenarioServe(listen, anchor, scenario string) error {
	return ServeScenarioVersion(listen, anchor, scenario, "demo")
}

// ServeScenarioVersion supplies the real binary version without a user argument.
func ServeScenarioVersion(listen, anchor, scenario, version string) error {
	s, e := loadScenario(anchor, scenario)
	if e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return wallscenario.Serve(ctx, s, listen, version, os.Stdout)
}

func loadScenario(anchor, scenario string) (*wallscenario.Scenario, error) {
	at := time.Now()
	var e error
	if anchor != "" {
		at, e = time.Parse(time.RFC3339, anchor)
		if e != nil {
			return nil, fmt.Errorf("invalid --anchor: %w", e)
		}
	}
	return wallscenario.Load(scenario, at)
}
