package main

import (
	"fmt"
	"os"

	"github.com/arran4/wall/cmd/wall/dispatch"
	"github.com/arran4/wall/internal/wallclient"
)

type clientCommands struct{}

func (clientCommands) AuthLogin(host string, stdin, replace, web, noBrowser bool, tenant string) error {
	return wallclient.AuthLogin(host, stdin, replace, web, noBrowser, tenant)
}
func (clientCommands) AuthStatus(host, account string) error {
	return wallclient.AuthStatus(host, account)
}
func (clientCommands) AuthLogout(host, account string, localOnly bool) error {
	return wallclient.AuthLogout(host, account, localOnly)
}
func (clientCommands) PostAdd(host, account, body string, files []string, event, card string) error {
	return wallclient.PostAdd(host, account, body, files, event, card)
}

func runClient(args []string) error {
	root, e := dispatch.NewRootWithOptions("wall", version, "", "", dispatch.RootOptions{Dispatcher: clientCommands{}})
	if e != nil {
		return e
	}
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help") {
		fmt.Fprintln(os.Stderr, "Server: wall serve [flags] (or wall [flags]); wall version")
		root.UsageRecursive()
		return nil
	}
	return root.Execute(args)
}
