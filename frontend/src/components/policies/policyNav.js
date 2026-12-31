import {
	BellRing,
	CalendarClock,
	Camera,
	Clock,
	Gauge,
	GitMerge,
	History,
	Layers,
	Plug,
	RotateCcw,
	SlidersHorizontal,
	UserCheck,
	Users,
} from "lucide-react";
import { cardsWithErrors } from "../../utils/policyInheritance";

const ALL = [
	{ key: "schedule", label: "Schedule", icon: CalendarClock },
	{
		key: "recurring-window",
		label: "Recurring window",
		icon: Clock,
		indent: true,
	},
	{ key: "batch", label: "Batch", icon: Gauge, indent: true },
	{ key: "snapshot", label: "Snapshot", icon: Camera },
	{ key: "reboots", label: "Reboots", icon: RotateCcw },
	{ key: "run-options", label: "Run options", icon: SlidersHorizontal },
	{ key: "integrations", label: "Integrations", icon: Plug },
	{ key: "approval", label: "Approval", icon: UserCheck },
	{ key: "reporting", label: "Reporting", icon: BellRing },
	{
		key: "coordination",
		label: "Coordination",
		icon: GitMerge,
		policyOnly: true,
	},
	{ key: "assignments", label: "Assignments", icon: Users, policyOnly: true },
	{
		key: "rollout-rings",
		label: "Rollout rings",
		icon: Layers,
		policyOnly: true,
	},
	{ key: "rollouts", label: "Rollouts", icon: History, policyOnly: true },
];

const LEGACY_TABS = { rings: "rollout-rings" };

export const navEntries = ({
	prefix,
	showWindow,
	override = false,
	errors,
}) => {
	const flagged = cardsWithErrors(errors);
	return ALL.filter((e) => {
		if (e.key === "recurring-window" && !showWindow) return false;
		if (e.key === "batch" && override) return false;
		if (e.policyOnly && override) return false;
		return true;
	}).map((e) => ({
		id: `${prefix}${e.key}`,
		key: e.key,
		label: e.label,
		icon: e.icon,
		indent: e.indent,
		error: flagged.has(e.key),
	}));
};

export const sectionFromLink = (tab, hash, prefix, entries) => {
	const fromHash = hash?.startsWith(`#${prefix}`)
		? hash.slice(prefix.length + 1)
		: null;
	const keys = [fromHash, LEGACY_TABS[tab] ?? tab];
	return keys.find((k) => k && entries.some((e) => e.key === k)) ?? null;
};
