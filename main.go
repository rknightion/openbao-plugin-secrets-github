// Package main can be used to build the OpenBao GitHub secrets plugin.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/hashicorp/go-hclog"
	"github.com/openbao/openbao/sdk/v2/plugin"

	"github.com/rknightion/openbao-plugin-secrets-github/github"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, plugin.ServeMultiplex); err != nil {
		fatalErr(err)
	}
}

func run(args []string, stdout io.Writer, serve func(*plugin.ServeOpts) error) error {
	if len(args) == 1 {
		switch args[0] {
		case "--version", "-version":
			_, err := fmt.Fprintln(stdout, github.VersionString())

			return err
		}
	}

	return serve(&plugin.ServeOpts{
		BackendFactoryFunc: github.Factory,
	})
}

func fatalErr(err error) {
	hclog.New(&hclog.LoggerOptions{}).Error(
		"plugin shutting down",
		"error",
		err,
	)
	os.Exit(1)
}
