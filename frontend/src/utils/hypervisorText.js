import { formatDate } from "./api";

export const STUCK_GUEST_GUIDE =
	"https://patchmon.net/docs/patchmon-admin-guide#if-a-snapshot-task-was-interrupted";

const ROLLBACK_TOOLS = { vm: "qm", container: "pct" };

const rollbackCommand = (guest, name) =>
	Object.hasOwn(ROLLBACK_TOOLS, guest.kind ?? "")
		? `${ROLLBACK_TOOLS[guest.kind]} rollback ${guest.external_id} ${name}`
		: null;

const PLATFORM_TEXT = {
	proxmox: {
		policyPath: "/etc/patchmon/policy.yaml",
		snapshotsNeed: "Proxmox VE 9.1 or newer",
		updateNode: (node) => `Update Proxmox VE on ${node}`,
		storageFix:
			"PatchMon supports LVM-thin and local ZFS. Proxmox VE cannot snapshot a container with a bind mount at all, so remove the bind mount or turn the snapshot off for this host.",
		stuckFix:
			"In Proxmox VE, check in the guest's task history that no snapshot task is still running. Then follow the recovery steps in the guide in their order. Do not unlock a virtual machine first.",
		frozenFix:
			"In Proxmox VE, check whether its file systems are frozen and thaw them. The guide has the steps.",
		hangingFix:
			"In Proxmox VE, open the guest's task history and read the log of the snapshot task to see what it waits for. The guide says what to do then.",
		rollback: ({ guest, node, name }) => ({
			steps: [
				`Open the Proxmox VE web interface for ${node}.`,
				`Select ${guestTitle(guest)}, then Snapshots.`,
				`Select ${name}, then Rollback.`,
				"Start the guest if it is not running afterwards.",
			],
			command: rollbackCommand(guest, name),
		}),
	},
};

const NEUTRAL_TEXT = {
	policyPath: "policy.yaml",
	snapshotsNeed: "a newer version of the hypervisor",
	updateNode: (node) => `Update ${node}`,
	storageFix: null,
	frozenFix:
		"Check in the hypervisor whether the file systems of this guest are frozen, and thaw them.",
	hangingFix: "Check in the hypervisor what the snapshot task waits for.",
	stuckFix:
		"Check in the hypervisor that no snapshot task is still running for this guest. Then follow the recovery steps in the guide.",
	rollback: ({ guest, node, name }) => ({
		steps: [
			`Open the hypervisor on ${node}.`,
			`Find ${guestTitle(guest)} and go back to the snapshot ${name}.`,
			"Start the guest if it is not running afterwards.",
		],
		command: null,
	}),
};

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

const FOLLOWS_BY_ITSELF =
	"PatchMon finds it there by itself, usually within 15 minutes.";

export const linkProblemText = (link, hostName) => {
	switch (link?.problem) {
		case "ambiguous": {
			if (link.trust === "verified") return null;
			const { names, verb } = rivals(link);
			return {
				text: `${hostName} is linked to ${guestOnNode(link.guest, link.node)}, but ${names} ${verb} it too.`,
				fix: link.can_verify
					? `If ${guestTitle(link.guest)} is the right one, verify the link. If not, choose another guest.`
					: `Choose the right one. If that is ${guestTitle(link.guest)}, choose it again to keep it.`,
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
		case "gone": {
			const fix =
				"Detect again to look for a match, or choose the right guest.";
			return link.guest && link.node
				? {
						text: `${idLabel(link.guest)} ${link.guest.external_id} is no longer on ${link.node.name || "its hypervisor"}.`,
						fix: `If the guest was moved to another node of its cluster, ${FOLLOWS_BY_ITSELF} Otherwise: ${fix}`,
					}
				: {
						text: `PatchMon no longer finds the guest that ${hostName} was linked to.`,
						fix,
					};
		}
		default:
			return null;
	}
};

export const isWaiting = (link) =>
	link?.state === "none" && link.problem === "gone";

const ERROR_TEXT = {
	confirm_mismatch:
		"That is not the ID of the linked guest. Look it up in the hypervisor and type it again.",
	confirm_no_match:
		"This link cannot be confirmed, because the host and the guest share no UUID or MAC address. If this is the wrong guest, choose another.",
	confirm_ambiguous:
		"This link cannot be confirmed by hand, because this host matches more than one guest. Use Verify instead.",
	confirm_other_host:
		"This link cannot be confirmed by hand, because another host matches this guest too. Use Verify instead.",
	thaw_not_confirmable:
		"There is nothing to confirm, or the hypervisor says that the file systems of this guest are still frozen.",
	snapshot_in_use:
		"This snapshot cannot be deleted now. A patch run is using it, its guest needs attention first, or it is already gone.",
};

export const apiErrorText = (error, fallback) => {
	const data = error?.response?.data;
	return (
		(Object.hasOwn(ERROR_TEXT, data?.code ?? "") && ERROR_TEXT[data.code]) ||
		data?.error ||
		fallback
	);
};

const hostAsGuest = ({ host, node, label, id }) =>
	id ? `${host} (${label} ${id} on ${node})` : `${host} on ${node}`;

const REASONS = {
	not_linked: ({ host }) => ({
		text: `${host} is not linked to a hypervisor.`,
		fix: "Link it.",
	}),
	link_ambiguous: ({ host }) => ({
		text: `${host} matches more than one guest.`,
		fix: "Choose the right one.",
	}),
	link_not_verified: ({ host }) => ({
		text: `${host} is linked, but the link is not verified.`,
		fix: "Verify the link.",
	}),
	link_changed: ({ host }) => ({
		text: `The guest linked to ${host} has changed.`,
		fix: "Check the link and verify it again.",
	}),
	link_mismatch: ({ host }) => ({
		text: `${host} matches another guest, not the one it is linked to.`,
		fix: "Verify the link, or choose the right guest.",
	}),
	guest_gone: ({ host, node, label, id }) => ({
		text: id
			? `${label} ${id} is no longer on ${node}.`
			: `The guest linked to ${host} is no longer on ${node}.`,
		fix: `If ${host} was moved to another node of its cluster, ${FOLLOWS_BY_ITSELF} If it was deleted or restored, link it again.`,
	}),
	node_offline: ({ node }) => ({
		text: `The agent on ${node} is offline.`,
		fix: "Bring it back online.",
	}),
	inventory_stale: ({ node }) => ({
		text: `${node} has not sent its guest list for over an hour.`,
		fix: `Check the agent on ${node}.`,
	}),
	node_agent_too_old: ({ node }) => ({
		text: `The agent on ${node} is too old to take snapshots.`,
		fix: `Update the agent on ${node}.`,
	}),
	host_agent_too_old: ({ host, canConfirm }) => ({
		text: `The agent on ${host} is too old to prove the link.`,
		fix: canConfirm ? "Update it, or confirm the link by hand." : "Update it.",
	}),
	inventory_not_allowed: ({ node, platform }) => ({
		text: `${node} does not share its guest list.`,
		fix: `As root on ${node}, set this line in ${platformText(platform).policyPath}:`,
		line: "allow_guest_inventory: true",
	}),
	snapshots_not_allowed: ({ node, platform }) => ({
		text: `Snapshots are not allowed on ${node}.`,
		fix: `As root on ${node}, set this line in ${platformText(platform).policyPath}:`,
		line: "allow_guest_snapshots: true",
	}),
	hypervisor_too_old: ({ node, platform }) => ({
		text: `Snapshots need ${platformText(platform).snapshotsNeed}. ${startSentence(node)} runs an older version.`,
		fix: `${platformText(platform).updateNode(node)}, or turn the snapshot off for this host.`,
	}),
	snapshots_not_supported: ({ node }) => ({
		text: `PatchMon cannot take snapshots on ${node}.`,
	}),
	storage_unsupported: ({ host, platform }) => ({
		text: `A disk or mount of ${host} is on storage PatchMon cannot snapshot.`,
		fix: platformText(platform).storageFix,
	}),
	storage_too_full: ({ host, node, used, limit }) => ({
		text:
			used != null && limit != null
				? `The storage for ${host} is ${used}% full. The limit on ${node} is ${limit}%.`
				: `The storage for ${host} is too full for a snapshot.`,
		fix: "Free some space.",
	}),
	guest_protected: ({ host }) => ({
		text: `${host} uses high availability or replication. PatchMon does not take snapshots of these yet.`,
	}),
	guest_locked: ({ host, node }) => ({
		text: `${node} is busy with another task on ${host}.`,
		fix: "Try again later.",
	}),
	guest_left_locked: ({ host, node, platform }) => ({
		text: `An interrupted snapshot task on ${node} left ${host} locked.`,
		fix: platformText(platform).stuckFix,
		guide: STUCK_GUEST_GUIDE,
	}),
	guest_left_paused: ({ host, node, platform }) => ({
		text: `An interrupted snapshot task on ${node} left ${host} paused, so it does not run.`,
		fix: platformText(platform).stuckFix,
		guide: STUCK_GUEST_GUIDE,
	}),
	guest_paused: ({ host, node }) => ({
		text: `${host} is paused on ${node}.`,
		fix: "Check in the hypervisor why it is paused.",
	}),
	guest_not_here: ({ node, label, id }) => ({
		text: `${id ? `${label} ${id}` : "The guest"} is no longer on ${node}.`,
		fix: "Find out which hypervisor has the guest now. If its link there cannot be verified, delete the snapshot in that hypervisor.",
	}),
	node_busy: ({ node }) => ({
		text: `${node} is still being patched or restarted. PatchMon takes no snapshot there until that has ended.`,
		fix: "Patch this host again when that has ended.",
	}),
	guest_frozen: ({ platform, thawed, hostDeleted, ...at }) => ({
		text: `After a snapshot, the file systems of ${hostAsGuest(at)} may still be frozen, so programs in it cannot write. PatchMon does not repair this${hostDeleted ? "" : " and patches nothing on this host until they are thawed"}.${thawed === null ? " PatchMon does not know whether the guest is running again." : ""}`,
		fix: platformText(platform).frozenFix,
		guide: STUCK_GUEST_GUIDE,
	}),
	task_hanging: ({ platform, since, hostDeleted, ...at }) => ({
		text: `A snapshot task for ${hostAsGuest(at)} has been running ${since ? `since ${since}` : "for more than 10 minutes"} and does not end. The guest may be frozen. PatchMon does not stop the task${hostDeleted ? "" : " and patches nothing on this host until it has ended"}.`,
		fix: platformText(platform).hangingFix,
		guide: STUCK_GUEST_GUIDE,
	}),
	proof_failed: ({ host, node, id, canConfirm }) => ({
		text: `${node} could not confirm that ${id ? `guest ${id}` : "the linked guest"} is ${host}.`,
		fix: canConfirm
			? "Check that the right guest is linked, then verify again or confirm it by hand."
			: "Check that the right guest is linked, then verify again.",
	}),
	provider_busy: ({ node }) => ({
		text: `${node} is already making or removing another snapshot.`,
		fix: "Try again later.",
	}),
	snapshot_exists: ({ host }) => ({
		text: `${host} already has a PatchMon snapshot.`,
		fix: "Delete that snapshot, then try again.",
	}),
	snapshot_failed: ({ host, node }) => ({
		text: `The snapshot of ${host} failed.`,
		fix: `Check the task log on ${node}.`,
	}),
	snapshot_timeout: ({ host, node }) => ({
		text: `The snapshot of ${host} did not finish in time, and PatchMon does not know whether it still will.`,
		fix: `Check on ${node} whether it is still running, then patch ${host} again.`,
	}),
	node_no_answer: ({ host, node }) => ({
		text: `${node} did not answer in time, so PatchMon did not start a snapshot.`,
		fix: `Check the agent on ${node}, then patch ${host} again.`,
	}),
	check_failed: ({ host, node }) => ({
		text: `${node} could not check ${host}, so PatchMon did not start a snapshot.`,
		fix: `Check the agent on ${node}, then patch ${host} again.`,
	}),
	old_snapshot_not_removed: ({ host }) => ({
		text: `The older snapshot of ${host} could not be deleted, so PatchMon did not take a new one.`,
		fix: "The list of snapshots on the host's page says why.",
	}),
	not_our_snapshot: ({ node }) => ({
		text: "This snapshot was changed outside PatchMon, so PatchMon does not delete it.",
		fix: `Delete it on ${node} if you no longer need it.`,
	}),
	window_closed: () => ({
		text: "The maintenance window closed before patching could start.",
		fix: "Nothing. The next window tries again.",
	}),
	guest_offline: ({ host }) => ({
		text: `${host} went offline before patching could start.`,
		fix: "Check that it is running and its agent is connected.",
	}),
	refused_by_policy: ({ node, platform }) => ({
		text: `${node} refused, because of its ${platformText(platform).policyPath}.`,
		fix: "Check what that file allows.",
	}),
};

const DELETE_REASONS = {
	snapshot_failed: ({ node }) => ({
		text: `Deleting it on ${node} failed.`,
		fix: `Check the task log on ${node}.`,
	}),
	snapshot_timeout: ({ node }) => ({
		text: `Deleting it on ${node} did not finish in time.`,
	}),
	node_no_answer: ({ node }) => ({
		text: `${node} did not answer in time.`,
		fix: `Check the agent on ${node}.`,
	}),
	check_failed: ({ node }) => ({
		text: `${node} ran into an error when it checked the guest.`,
		fix: `Check the agent on ${node}.`,
	}),
	not_our_snapshot: ({ node }) => ({
		text: "It was changed outside PatchMon.",
		fix: `Delete it on ${node} if you no longer need it.`,
	}),
};

export const deleteProblem = (snapshot) => {
	const code = snapshot.last_code;
	const node = snapshot.node_name || "the hypervisor";
	const info = Object.hasOwn(DELETE_REASONS, code ?? "")
		? DELETE_REASONS[code]({ node })
		: reasonInfo(
				code,
				{
					node: snapshot.node_name,
					label: snapshot.id_label,
					id: snapshot.external_id,
					platform: snapshot.platform,
				},
				snapshot.last_error,
			);
	return [startSentence(info.text), info.fix, info.line]
		.filter(Boolean)
		.join(" ");
};

export const nodeIsGone = (snapshot) =>
	Boolean(snapshot.node_name) && snapshot.node_host_id === null;

const STUCK_CODES = new Map([
	["guest_locked", "guest_left_locked"],
	["guest_paused", "guest_left_paused"],
	["guest_frozen", "guest_frozen"],
	["task_hanging", "task_hanging"],
]);

export const stuckCode = (snapshot) =>
	STUCK_CODES.get(snapshot?.stuck_code) ?? null;

export const isGuestStuck = (code) => [...STUCK_CODES.values()].includes(code);

const LEFT_CODES = new Set(["guest_not_here", "identity_changed"]);

export const guestLeft = (snapshot) => LEFT_CODES.has(snapshot?.last_code);

export const stepCode = (run, step) => {
	const code = step?.code ?? null;
	const snapshot = run?.guest_snapshot;
	return code && code === snapshot?.stuck_code ? stuckCode(snapshot) : code;
};

const VERIFY_REASONS = {
	guest_offline: ({ host }) => ({
		text: `The agent on ${host} is offline, so PatchMon cannot check the link.`,
		fix: "Check that the host is running and its agent is connected, then verify again.",
	}),
	node_no_answer: ({ node }) => ({
		text: `${node} did not answer in time, so PatchMon could not check the link.`,
		fix: `Check the agent on ${node}, then verify again.`,
	}),
	check_failed: ({ node }) => ({
		text: `${node} ran into an error and could not check the link.`,
		fix: `Check the agent on ${node}, then verify again.`,
	}),
	provider_busy: ({ node }) => ({
		text: `${node} was busy with other tasks for too long, so PatchMon did not check the link.`,
		fix: "Verify again later.",
	}),
};

const VERIFY_ENDED_REASONS = {
	node_offline: ({ host, node }) => ({
		text: `The agent on ${node} or on ${host} went offline, so PatchMon could not check the link.`,
		fix: "Check that both agents are connected, then verify again.",
	}),
};

const VERIFY_CODES = new Set([
	"guest_offline",
	"host_agent_too_old",
	"node_agent_too_old",
	"node_offline",
]);

export const isVerifyReason = (code) => VERIFY_CODES.has(code);

const verifyText = (reasons, code, params) => {
	const { text, fix } = reasons[code]({
		host: params.host || "this host",
		node: params.node || "the hypervisor",
	});
	return { text: startSentence(text), fix };
};

export const verifyReason = (code, params) =>
	Object.hasOwn(VERIFY_REASONS, code ?? "")
		? verifyText(VERIFY_REASONS, code, params)
		: reasonInfo(code, params);

export const verifyEndedReason = (code, params) =>
	Object.hasOwn(VERIFY_ENDED_REASONS, code ?? "")
		? verifyText(VERIFY_ENDED_REASONS, code, params)
		: verifyReason(code, params);

const REASON_ALIASES = { identity_changed: "link_changed" };

const startSentence = (text) =>
	text.replace(
		/^(this host|the hypervisor)\b/,
		(m) => m.charAt(0).toUpperCase() + m.slice(1),
	);

export const reasonInfo = (code, params = {}, message = null) => {
	const key = REASON_ALIASES[code] ?? code;
	const make = Object.hasOwn(REASONS, key ?? "") ? REASONS[key] : null;
	if (!make) {
		return {
			text: message || "PatchMon could not take a snapshot.",
			fix: null,
			line: null,
		};
	}
	const info = make({
		host: params.host || "this host",
		node: params.node || "the hypervisor",
		label: params.label || "Guest",
		id: params.id,
		since: params.since && formatDate(params.since),
		thawed: params.thawed,
		hostDeleted: params.hostDeleted === true,
		platform: params.platform,
		canConfirm: params.canConfirm !== false,
		used: params.n,
		limit: params.m,
	});
	return { fix: null, line: null, ...info, text: startSentence(info.text) };
};

export const NOT_PATCHED = "not_patched";
export const PATCHED_WITHOUT = "patched_without_snapshot";

export const HIDDEN_HOST = "A host you cannot see";

export const platformOf = (hypervisors, nodeHostId) => {
	const list = hypervisors ?? [];
	const node = list.find((h) => h.node_host_id === nodeHostId);
	if (node) return node.platform;
	const platforms = new Set(list.map((h) => h.platform));
	return platforms.size === 1 ? [...platforms][0] : null;
};

export const entryInfo = (entry, platform = null) => {
	const info = reasonInfo(
		entry.reason,
		{ platform, ...entry.params, host: entry.host_name || "this host" },
		entry.message,
	);
	return entry.params || !entry.message
		? info
		: { ...info, text: entry.message };
};

export const verifyEntryInfo = (entry, platform = null) =>
	Object.hasOwn(VERIFY_REASONS, entry.reason ?? "")
		? verifyReason(entry.reason, {
				node: entry.params?.node,
				host: entry.host_name,
			})
		: entryInfo(entry, platform);

export const hostsCount = (n) => `${n} ${n === 1 ? "host" : "hosts"}`;

export const outcomeCounts = (report, withoutIds = new Set()) => {
	const listed = report?.hosts ?? [];
	let without = 0;
	for (const h of listed) {
		if (withoutIds.has(h.host_id) || h.outcome === PATCHED_WITHOUT)
			without += 1;
	}
	const unlisted = Math.max(0, (report?.total ?? 0) - listed.length);
	if (unlisted > 0 && listed.length > 0) {
		if (listed.every((h) => h.outcome === PATCHED_WITHOUT)) without += unlisted;
	}
	return { without, waiting: (report?.total ?? 0) - without };
};

export const notReadySentences = ({ without, waiting }) =>
	[
		waiting > 0 &&
			`${hostsCount(waiting)} will not be patched until ${waiting === 1 ? "it is" : "they are"} ready.`,
		without > 0 && `${hostsCount(without)} will be patched without a snapshot.`,
	].filter(Boolean);

export const groupByOutcome = (hosts) =>
	[
		{
			outcome: NOT_PATCHED,
			title: "Not patched until ready",
			hosts: hosts.filter((h) => h.outcome !== PATCHED_WITHOUT),
		},
		{
			outcome: PATCHED_WITHOUT,
			title: "Patched without a snapshot",
			hosts: hosts.filter((h) => h.outcome === PATCHED_WITHOUT),
		},
	].filter((group) => group.hosts.length > 0);

const refusedHosts = (error) => {
	const data = error?.response?.data;
	return data?.code === "snapshot_not_ready" && Array.isArray(data.hosts)
		? data.hosts
		: [];
};

const entrySentence = (entry) => {
	const { text, fix, line } = entryInfo(entry);
	return [text, fix, line].filter(Boolean).join(" ");
};

const refusedSentence = (entries) => {
	const why = entries.map(entrySentence).join(" ");
	return entries.every((e) => e.reason === "snapshot_not_ready" && e.message)
		? why
		: `Not patched, because no snapshot can be taken first. ${why}`;
};

export const snapshotRefusalText = (error) => {
	const data = error?.response?.data;
	if (data?.code !== "snapshot_not_ready") return null;
	const hosts = refusedHosts(error);
	if (hosts.length === 0) return data.error || "Not ready for a snapshot.";
	return refusedSentence(hosts);
};

export const snapshotSkipText = (skipped) =>
	skipped?.code === "snapshot_not_ready" ? refusedSentence([skipped]) : null;

export const snapshotWarningText = (warnings) => {
	const list = (warnings ?? []).filter((w) => w?.reason);
	if (list.length === 0) return null;
	return `${list.length === 1 ? "This run patches without a snapshot." : `${hostsCount(list.length)} will be patched without a snapshot.`} ${entrySentence(list[0])}`;
};

export const SNAPSHOT_STATES = {
	creating: { label: "Being taken", badge: "badge-primary" },
	present: { label: "Available", badge: "badge-success" },
	deleting: { label: "Being deleted", badge: "badge-secondary" },
	deleted: { label: "Deleted", badge: "badge-secondary" },
	failed: { label: "Failed", badge: "badge-danger" },
	missing: { label: "No longer there", badge: "badge-warning" },
	stuck: { label: "Needs attention", badge: "badge-danger" },
};

export const snapshotState = (state) =>
	SNAPSHOT_STATES[state] ?? { label: "Unknown", badge: "badge-secondary" };

export const rollbackHelp = (snapshot) =>
	platformText(snapshot.platform).rollback({
		guest: snapshot,
		node: snapshot.node_name || "the hypervisor",
		name: snapshot.name,
	});
