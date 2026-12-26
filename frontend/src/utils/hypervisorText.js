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

export const guestOnNode = (guest, node = guest?.node) =>
	`${guestTitle(guest)}${onNode(node)}`;

export const hostLabel = (host) =>
	host?.friendly_name || host?.hostname || host?.name || "This host";

const STALE_AFTER_MS = 60 * 60 * 1000;

export const isInventoryStale = (reportedAt, now = Date.now()) => {
	const at = Date.parse(reportedAt ?? "");
	return Number.isFinite(at) && now - at > STALE_AFTER_MS;
};

export const moreGuests = (link) => {
	const more = (link.candidates_total ?? 0) - (link.candidates ?? []).length;
	return more > 0 ? ` and ${more} more` : "";
};

const rivals = (link) => {
	const others = (link.candidates ?? []).filter((g) => g.id !== link.guest?.id);
	const more = others.length > 0 ? moreGuests(link) : "";
	return {
		names:
			others.map((g) => guestOnNode(g)).join("; ") + more || "another guest",
		verb: others.length > 1 || more ? "match" : "matches",
	};
};

export const isClaimed = (link) =>
	link?.state === "linked" && link.problem === "ambiguous";

export const claimedNote = (link) => {
	if (!isClaimed(link) || link.trust !== "verified") return null;
	const { names, verb } = rivals(link);
	return `${names.charAt(0).toUpperCase()}${names.slice(1)} ${verb} this host too. That does not affect this link.`;
};

export const linkProblemText = (link, hostName) => {
	switch (link?.problem) {
		case "ambiguous": {
			if (link.trust === "verified") return null;
			const { names, verb } = rivals(link);
			return {
				text: `${hostName} is linked to ${guestOnNode(link.guest, link.node)}, but ${names} ${verb} it too.`,
				fix: `Choose the right one. If that is ${guestTitle(link.guest)}, choose it again to keep it.`,
			};
		}
		case "changed":
			return {
				text: `The guest linked to ${hostName} has changed.`,
				fix: "Check that this is still the right guest. If it is not, choose another, or detect again to replace it with the guest that matches now.",
			};
		case "mismatch":
			return {
				text: `${hostName} matches another guest, not the one it is linked to.`,
				fix: "If the linked guest is wrong, choose another, or detect again to link the guest that matches.",
			};
		case "gone":
			return {
				text:
					link.guest && link.node
						? `${idLabel(link.guest)} ${link.guest.external_id} is no longer on ${link.node.name || "its hypervisor"}.`
						: `The guest linked to ${hostName} is no longer in any guest list. PatchMon links it again if it comes back.`,
				fix: "Choose the right guest, or detect again to look for a match.",
			};
		default:
			return null;
	}
};

export const isWaiting = (link) =>
	link?.state === "none" && link.problem === "gone";

export const apiErrorText = (error, fallback) =>
	error?.response?.data?.error || fallback;
