export const gethomepageConfig = (server_url, credentials) => `- PatchMon:
    href: "${server_url}"
    description: PatchMon Statistics
    icon: "${server_url}/assets/logo_square_default.svg"
    widget:
      type: customapi
      url: "${server_url}/api/v1/gethomepage/stats"
      headers:
        Authorization: Basic ${credentials}
      mappings:
        - field: total_hosts
          label: Total Hosts
        - field: hosts_needing_updates
          label: Needs Updates
        - field: security_updates
          label: Security Updates`;

export const GETHOMEPAGE_MAPPINGS = [
	{
		title: "Security Updates",
		yaml: `mappings:
  - field: security_updates
    label: Security Updates
  - field: hosts_with_security_updates
    label: Hosts at Risk`,
	},
	{
		title: "Up-to-Date Hosts",
		yaml: `mappings:
  - field: up_to_date_hosts
    label: Up-to-Date Hosts
  - field: total_hosts
    label: Total Hosts`,
	},
	{
		title: "Recent Activity",
		yaml: `mappings:
  - field: recent_updates_24h
    label: Updates (24h)
  - field: total_hosts
    label: Total Hosts`,
	},
];
