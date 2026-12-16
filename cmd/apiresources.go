package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

// apiResourceOverridesEnv holds comma-separated "<key>=<label>" overrides
// that are applied after all --set-api-resource flags (highest precedence).
const apiResourceOverridesEnv = "API_RESOURCE_OVERRIDES"

// stringListFlag collects every occurrence of a repeatable flag.
type stringListFlag []string

func (f *stringListFlag) String() string { return strings.Join(*f, ",") }

func (f *stringListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

// buildAPIResourceTable applies, in order: the static table, the CLI
// overrides, then the env overrides.
func buildAPIResourceTable(cli []string, env string) (*apiresources.Table, error) {
	t := apiresources.NewDefaultTable()
	if err := t.SetAll(cli, apiresources.SourceCLI); err != nil {
		return nil, fmt.Errorf("--set-api-resource: %w", err)
	}
	if err := t.SetAll(apiresources.ParseOverrideList(env), apiresources.SourceEnv); err != nil {
		return nil, fmt.Errorf("%s: %w", apiResourceOverridesEnv, err)
	}
	return t, nil
}

// validateAPIResourceFlags checks flag combinations and returns the output format.
func validateAPIResourceFlags(list, outputSet bool, output string, interval time.Duration) (apiresources.Format, error) {
	if outputSet && !list {
		return "", fmt.Errorf("--api-resources-output requires --list-api-resources")
	}
	if interval < 0 {
		return "", fmt.Errorf("--api-resource-scan-interval must not be negative, got %s", interval)
	}
	f, err := apiresources.ParseFormat(output)
	if err != nil {
		return "", fmt.Errorf("--api-resources-output: %w", err)
	}
	return f, nil
}

// isFlagSet reports whether name was given explicitly on the command line.
func isFlagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// mustAPIResourceTable validates the API resource flags and builds the table.
// It exits on invalid configuration, and after printing the table for
// --list-api-resources; neither contacts the cluster.
func mustAPIResourceTable(
	cli []string,
	list, outputSet bool,
	output string,
	interval time.Duration,
) *apiresources.Table {
	format, err := validateAPIResourceFlags(list, outputSet, output, interval)
	if err != nil {
		setupLog.Error(err, "invalid API resource flags")
		os.Exit(1)
	}
	table, err := buildAPIResourceTable(cli, os.Getenv(apiResourceOverridesEnv))
	if err != nil {
		setupLog.Error(err, "invalid API resource overrides")
		os.Exit(1)
	}
	if list {
		if err := apiresources.Write(os.Stdout, table, format); err != nil {
			setupLog.Error(err, "unable to list API resources")
			os.Exit(1)
		}
		os.Exit(0)
	}
	return table
}
