package main

// From ownmail cmd/ownmail/flags.go (main), adapted: OWNBRIDGE_ prefix.

import (
	"flag"
	"fmt"
	"strings"
)

// envName is the environment variable of a flag: OWNBRIDGE_ and the flag's
// name in upper case with "-" as "_" (-trusted-proxies:
// OWNBRIDGE_TRUSTED_PROXIES).
func envName(flagName string) string {
	return "OWNBRIDGE_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// parseFlags sets every flag of fs from its environment variable first and
// then parses args, so a flag on the command line wins over the
// environment.
func parseFlags(fs *flag.FlagSet, args []string, lookup func(string) (string, bool)) error {
	var err error
	fs.VisitAll(func(f *flag.Flag) {
		if err != nil {
			return
		}
		if v, ok := lookup(envName(f.Name)); ok {
			if e := f.Value.Set(v); e != nil {
				err = fmt.Errorf("%s: %w", envName(f.Name), e)
			}
		}
	})
	if err != nil {
		return err
	}
	return fs.Parse(args)
}
