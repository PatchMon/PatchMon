// Package apiscope is the one list of what a scoped API credential can be allowed to do.
package apiscope

import (
	"encoding/json"
	"strings"
)

// Limit says how a route keeps a credential to its host groups.
type Limit string

const (
	// LimitHost checks the host that the path names, directly or through one of its runs, scans or alerts.
	LimitHost Limit = "host"
	// LimitBody checks every host that host_ids in the body names.
	LimitBody Limit = "body"
	// LimitFilter returns, counts and changes only what belongs to the credential's hosts.
	LimitFilter Limit = "filter"
	// LimitRefuse refuses a credential that is limited to host groups.
	LimitRefuse Limit = "refuse"
)

// ModuleVulnerability is the licence module behind the vulnerability scopes.
const ModuleVulnerability = "pmvas"

// Action is one thing a credential can be allowed to do with a resource.
type Action struct {
	Key         string
	Label       string
	Description string
	// Permissions are what the role of whoever gives the action needs, all of them.
	Permissions []string
	// AsBefore marks an action that existed before the owner was checked on every request.
	AsBefore bool
	// Limit is the usual way its routes are kept to host groups. A route can only be stricter.
	Limit Limit
	// Unavailable is why the action has no routes, or "".
	Unavailable string
	// Writes marks an action that changes something or starts work.
	Writes bool
}

// Resource is a group of actions.
type Resource struct {
	Key         string
	Label       string
	Description string
	// Module is the licence module the resource needs, or "".
	Module  string
	Actions []Action
	// Retired actions stay on credentials that have them, do nothing and cannot be added.
	Retired []string
}

var resources = []Resource{
	{Key: "host", Label: "Hosts", Description: "Hosts and what they report", Retired: []string{"put", "patch", "update"}, Actions: []Action{
		{Key: "get", Label: "Read", Description: "List hosts and read their details, packages, reports and notes",
			Permissions: []string{"can_view_hosts", "can_view_packages"}, AsBefore: true, Limit: LimitFilter},
		{Key: "create", Label: "Create", Description: "Add a host, with its groups, and receive its enrolment credentials once",
			Permissions: []string{"can_manage_hosts"}, Limit: LimitFilter, Writes: true},
		{Key: "edit", Label: "Edit", Description: "Change a host's friendly name, notes and groups. Its groups also decide which Host Policy applies to it",
			Permissions: []string{"can_manage_hosts"}, Limit: LimitHost, Writes: true},
		{Key: "report", Label: "Request a report", Description: "Ask a host for a fresh report, and update its agent",
			Permissions: []string{"can_manage_hosts"}, Limit: LimitHost, Writes: true},
		{Key: "delete", Label: "Delete", Description: "Delete a host and its history",
			Permissions: []string{"can_manage_hosts"}, AsBefore: true, Limit: LimitHost, Writes: true},
	}},
	{Key: "host_group", Label: "Host groups", Description: "Host groups and their members", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List host groups and the hosts in them", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
		{Key: "manage", Label: "Manage", Description: "Create, change and delete host groups. A change can decide which Host Policy its hosts and later hosts get, with its alerts and integrations. Not for a credential that is limited to host groups",
			Permissions: []string{"can_manage_hosts"}, Limit: LimitRefuse, Writes: true},
	}},
	{Key: "package", Label: "Packages", Description: "Packages across all hosts", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List packages and the hosts that have them", Permissions: []string{"can_view_packages"}, Limit: LimitFilter},
	}},
	{Key: "repository", Label: "Repositories", Description: "Package repositories in use", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List repositories and the hosts that use them", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
	}},
	{Key: "patching", Label: "Patching", Description: "Patch runs and dry runs", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List patch runs, read their output, and see when a run on a host would start and what stands in its way", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
		{Key: "dry_run", Label: "Dry run", Description: "Start dry runs, which install nothing", Permissions: []string{"can_manage_patching"}, Limit: LimitHost, Writes: true},
		{Key: "run", Label: "Run", Description: "Start and retry patch runs. Host Policies and approvals apply as for a run started by hand. A run that starts now skips the start time of the policy, and no run waits for its maintenance window. A run that may reboot its host also needs Reboots: Reboot",
			Permissions: []string{"can_manage_patching"}, Limit: LimitHost, Writes: true},
		{Key: "stop", Label: "Stop", Description: "Stop a patch run", Permissions: []string{"can_manage_patching"}, Limit: LimitHost, Writes: true},
	}},
	{Key: "reboot", Label: "Reboots", Description: "Host reboots", Actions: []Action{
		{Key: "get", Label: "Read", Description: "Read the reboot history", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
		{Key: "run", Label: "Reboot", Description: "Reboot hosts, now or later, and cancel a waiting reboot", Permissions: []string{"can_reboot_hosts"}, Limit: LimitHost, Writes: true},
	}},
	{Key: "compliance", Label: "Compliance", Description: "Compliance scans and their results", Actions: []Action{
		{Key: "get", Label: "Read", Description: "Read the summary, scans, results, rules and trends", Permissions: []string{"can_view_reports"}, Limit: LimitFilter},
		{Key: "scan", Label: "Scan", Description: "Start and cancel compliance scans", Permissions: []string{"can_manage_compliance"}, Limit: LimitHost, Writes: true},
	}},
	{Key: "alert", Label: "Alerts", Description: "Alerts and their history", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List alerts, and read their details, history and counts", Permissions: []string{"can_view_reports"}, Limit: LimitFilter},
		{Key: "manage", Label: "Manage", Description: "Assign, acknowledge and resolve alerts", Permissions: []string{"can_manage_alerts"}, Limit: LimitHost, Writes: true},
	}},
	{Key: "docker", Label: "Docker", Description: "Docker hosts, containers, images, networks and volumes", Actions: []Action{
		{Key: "get", Label: "Read", Description: "List Docker hosts, containers, images, networks and volumes", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
		{Key: "check", Label: "Check images", Description: "Check for image updates", Permissions: []string{"can_manage_docker"}, Limit: LimitHost, Writes: true},
	}},
	{Key: "policy", Label: "Host Policies", Description: "Host Policies", Actions: []Action{
		{Key: "get", Label: "Read", Description: "Read policies, and the policy that applies to a host", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
	}},
	{Key: "vulnerability", Label: "Vulnerabilities", Description: "Known vulnerabilities on hosts", Module: ModuleVulnerability, Actions: []Action{
		{Key: "get", Label: "Read", Description: "Read the summary, CVEs, affected packages and hosts, findings and scans", Permissions: []string{"can_view_hosts"}, Limit: LimitFilter},
		{Key: "scan", Label: "Scan", Description: "Start a CVE scan. It counts towards the scan allowance", Permissions: []string{"can_manage_hosts"}, Limit: LimitHost, Writes: true},
	}},
}

// permissionNames are the names on the Roles page.
var permissionNames = map[string]string{
	"can_manage_alerts":     "Manage Alerts",
	"can_manage_compliance": "Manage Compliance",
	"can_manage_docker":     "Manage Docker",
	"can_manage_hosts":      "Manage Hosts",
	"can_manage_patching":   "Manage Patching",
	"can_reboot_hosts":      "Reboot Hosts",
	"can_view_hosts":        "View Hosts",
	"can_view_packages":     "View Packages",
	"can_view_reports":      "View Reports",
}

// PermissionNames joins the names that the Roles page shows for permissions.
func PermissionNames(permissions ...string) string {
	names := make([]string, len(permissions))
	for i, p := range permissions {
		if names[i] = permissionNames[p]; names[i] == "" {
			names[i] = p
		}
	}
	return strings.Join(names, " and ")
}

// Resources returns the whole list in the order it is shown.
func Resources() []Resource { return resources }

// FindResource returns the resource called key.
func FindResource(key string) (Resource, bool) {
	for _, r := range resources {
		if r.Key == key {
			return r, true
		}
	}
	return Resource{}, false
}

// Find returns an action of the list. Retired actions are not in it.
func Find(resource, action string) (Action, bool) {
	r, _ := FindResource(resource)
	for _, a := range r.Actions {
		if a.Key == action {
			return a, true
		}
	}
	return Action{}, false
}

// Has reports whether scopes hold resource:action.
func Has(scopes map[string][]string, resource, action string) bool {
	for _, a := range scopes[resource] {
		if strings.TrimSpace(a) == action {
			return true
		}
	}
	return false
}

// Parse reads the stored scopes of a credential.
func Parse(stored []byte) (map[string][]string, error) {
	var scopes map[string][]string
	if len(stored) == 0 {
		return scopes, nil
	}
	err := json.Unmarshal(stored, &scopes)
	return scopes, err
}
