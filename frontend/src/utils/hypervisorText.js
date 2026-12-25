const PLATFORM_TEXT = {
	proxmox: { policyPath: "/etc/patchmon/policy.yaml" },
};

const NEUTRAL_TEXT = { policyPath: "policy.yaml" };

export const platformText = (platform) =>
	Object.hasOwn(PLATFORM_TEXT, platform ?? "")
		? PLATFORM_TEXT[platform]
		: NEUTRAL_TEXT;

export const KIND_LABELS = { vm: "VM", container: "Container" };

export const KIND_FILTERS = [
	{ value: "all", label: "All" },
	{ value: "vm", label: "Virtual machine" },
	{ value: "container", label: "Container" },
	{ value: "none", label: "Not linked" },
];

export const UNNAMED_HYPERVISOR = "Unnamed hypervisor";

export const GUEST_STATES = {
	running: { label: "Running", badge: "badge-success" },
	stopped: { label: "Stopped", badge: "badge-secondary" },
	paused: { label: "Paused", badge: "badge-warning" },
	unknown: { label: "Unknown", badge: "badge-secondary" },
};

export const guestState = (state) =>
	GUEST_STATES[state] ?? GUEST_STATES.unknown;

export const METHOD_LABELS = {
	uuid: "UUID",
	mac: "MAC address",
	manual: "Chosen by hand",
};

export const METHOD_SENTENCES = {
	uuid: "Linked automatically: the UUIDs match.",
	mac: "Linked automatically: the MAC addresses match.",
	manual: "Chosen by hand.",
};

export const idLabel = (guest) => guest?.id_label || "ID";

export const guestTitle = (guest) =>
	`${KIND_LABELS[guest?.kind] ?? "Guest"} ${guest?.external_id ?? ""}`.trim();

export const onNode = (node) => (node?.name ? ` on ${node.name}` : "");

export const hostLabel = (host) =>
	host?.friendly_name || host?.hostname || host?.name || "This host";

const STALE_AFTER_MS = 60 * 60 * 1000;

export const isInventoryStale = (reportedAt, now = Date.now()) => {
	const at = Date.parse(reportedAt ?? "");
	return Number.isFinite(at) && now - at > STALE_AFTER_MS;
};

export const linkProblemText = (link, hostName) => {
	switch (link?.problem) {
		case "ambiguous":
			return {
				text: `${hostName} matches more than one guest.`,
				fix: "Choose the right one.",
			};
		case "changed":
			return {
				text: `The guest linked to ${hostName} has changed.`,
				fix: "Check that this is still the right guest. If it is not, choose another, or detect again to replace it with the guest that matches now.",
			};
		case "gone":
			return {
				text:
					link.guest && link.node
						? `${idLabel(link.guest)} ${link.guest.external_id} is no longer on ${link.node.name || "its hypervisor"}.`
						: `The guest linked to ${hostName} no longer exists.`,
				fix: "Choose the right guest, or detect again to look for a match.",
			};
		default:
			return null;
	}
};

export const apiErrorText = (error, fallback) =>
	error?.response?.data?.error || fallback;
