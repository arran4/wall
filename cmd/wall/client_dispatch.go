package main

import (
	"fmt"
	"os"

	"github.com/arran4/wall/cmd/wall/dispatch"
	"github.com/arran4/wall/internal/wallclient"
)

type clientCommands struct{}

func (clientCommands) AuthLogin(host string, stdin, replace, web, noBrowser bool, tenant, card string, allCards bool, permission, duration, deviceName string) error {
	return wallclient.AuthLogin(host, stdin, replace, web, noBrowser, tenant, card, allCards, permission, duration, deviceName)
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

func (clientCommands) SkillExport(output string) error { return wallclient.SkillExport(output) }
func (clientCommands) SkillInstall(scope, agent string) error {
	return wallclient.SkillInstall(scope, agent)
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

func (clientCommands) AgentAuthLogin(host string, stdin, replace bool) error {
	return wallclient.AgentAuthLogin(host, stdin, replace)
}
func (clientCommands) AgentAuthStatus(host, tenant, agent, card string) error {
	return wallclient.AgentAuthStatus(host, tenant, agent, card)
}
func (clientCommands) AgentAuthLogout(host, tenant, agent, card string, localOnly bool) error {
	return wallclient.AgentAuthLogout(host, tenant, agent, card, localOnly)
}
func (clientCommands) AgentPostAdd(host, tenant, agent, body string, files []string, event, card string) error {
	return wallclient.AgentPostAdd(host, tenant, agent, body, files, event, card)
}

func (clientCommands) AttachmentList(host, account, search string, limit, offset int, card string) error {
	return wallclient.AttachmentList(host, account, search, limit, offset, card)
}
func (clientCommands) AttachmentDownload(host, account, output, sha256, card, attachment string) error {
	return wallclient.AttachmentDownload(host, account, output, sha256, card, attachment)
}

func (clientCommands) ScenarioList() error                { return wallclient.ScenarioList() }
func (clientCommands) ScenarioShow(scenario string) error { return wallclient.ScenarioShow(scenario) }
func (clientCommands) ScenarioValidate(anchor, scenario string) error {
	return wallclient.ScenarioValidate(anchor, scenario)
}
func (clientCommands) ScenarioApply(dataDir, anchor, scenario string) error {
	return wallclient.ScenarioApply(dataDir, anchor, scenario)
}
func (clientCommands) ScenarioServe(listen, anchor, scenario string) error {
	return wallclient.ServeScenarioVersion(listen, anchor, scenario, version)
}

func (clientCommands) JobSubmit(hostname, grantFile, bodyFile string, attach []string, card string) error {
	return wallclient.JobSubmit(hostname, grantFile, bodyFile, attach, card)
}
