import { Check } from "lucide-react";
import { useId } from "react";
import { inheritanceFor } from "../../utils/policyInheritance";
import {
	APPROVAL_OPTIONS,
	COMPLIANCE_MODE_OPTIONS,
	MANUAL_START_OPTIONS,
	NTH_OPTIONS,
	padTime,
	REBOOT_OPTIONS,
	RECURRENCE_OPTIONS,
	SCOPE_OPTIONS,
	scheduleScope,
	TRIGGER_OPTIONS,
	toggleWeekday,
	WEEKDAYS,
} from "../../utils/policySettings";
import HostDownOffNotice from "./HostDownOffNotice";
import {
	FieldError,
	NumberField,
	SectionCard,
	SegmentedField,
	TimeField,
	TimezoneField,
	TriStateField,
} from "./PolicyFields";

export const CARD_IDS = {
	schedule: "schedule",
	recurring: "recurring-window",
	batch: "batch",
	reboots: "reboots",
	runOptions: "run-options",
	integrations: "integrations",
	approval: "approval",
	reporting: "reporting",
};

const fallbackInherit = (mode) => inheritanceFor({ mode });

const bindSection = (
	section,
	{ settings, onChange, errors, mode, inherit },
) => {
	const values = settings?.[section] || {};
	const inh = inherit ?? fallbackInherit(mode);
	const bind = (key) => ({
		value: values[key],
		onChange: (v) => onChange(section, key, v),
		error: errors?.[`${section}.${key}`],
		inheritLabel: inh.label,
		inheritHint: inh.hint(`${section}.${key}`),
	});
	const numberBind = (key) => ({
		...bind(key),
		placeholder: mode === "default" ? undefined : "Inherit",
	});
	return { values, bind, numberBind, inh };
};

const cardId = (prefix, key) =>
	prefix ? `${prefix}${CARD_IDS[key]}` : undefined;

const SHORT_WEEKDAYS = WEEKDAYS.map((d) => ({
	value: d.value,
	label: d.short,
	title: d.label,
	ariaLabel: d.label,
}));

const WeekdayPicker = ({ value, onChange, error, disabled, hint }) => {
	const id = useId();
	const empty = !value || value.length === 0;
	return (
		<fieldset className="md:col-span-2" aria-describedby={`${id}-note`}>
			<legend className="block text-sm font-medium text-secondary-700 dark:text-white mb-1">
				Days of the week
			</legend>
			<div className="grid grid-cols-4 gap-1 rounded-lg p-1 bg-secondary-100 dark:bg-secondary-900/60 sm:inline-flex sm:flex-wrap">
				{WEEKDAYS.map((d) => {
					const on = (value || []).includes(d.value);
					return (
						<button
							key={d.value}
							type="button"
							aria-pressed={on}
							aria-label={d.label}
							title={d.label}
							disabled={disabled}
							onClick={() => onChange(toggleWeekday(value, d.value))}
							className={`inline-flex items-center justify-center gap-1 rounded-md px-3 text-sm font-medium transition-colors min-h-[44px] md:min-h-[34px] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50 ${
								on
									? "bg-primary-100 text-primary-900 ring-1 ring-primary-300 shadow-sm dark:bg-primary-600 dark:text-white dark:ring-primary-500"
									: "text-secondary-600 hover:text-secondary-900 hover:bg-white/60 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
							}`}
						>
							{on && <Check className="h-3.5 w-3.5" aria-hidden="true" />}
							{d.short}
						</button>
					);
				})}
			</div>
			<p
				id={`${id}-note`}
				className="mt-1 text-xs text-secondary-500 dark:text-secondary-300"
			>
				{empty && hint
					? hint
					: "Pick one or more days. Clear them all to inherit."}
			</p>
			<FieldError error={error} />
		</fieldset>
	);
};

export const ScheduleSection = (props) => {
	const { onChange, errors, mode, disabled, inherited, idPrefix } = props;
	const { values: sc, bind, numberBind, inh } = bindSection("schedule", props);
	const scope = scheduleScope(sc, {
		inherited,
		override: mode === "override",
	});
	const showWindow = scope.trigger === "recurring";
	const triggerDelay = scope.trigger === "on_available_delay";
	const manualDelay = sc.patch_delay_type === "delayed";
	const manualFixed = sc.patch_delay_type === "fixed_time";
	const ownNumber = {
		placeholder: undefined,
		inheritHint:
			"Enter a number. It is not inherited when the delay is set here.",
	};
	const manualHelp = [
		"For runs that a person or an AI assistant starts. The trigger does not change them.",
		manualDelay &&
			triggerDelay &&
			"They use the same delay as the trigger, set above.",
		manualFixed &&
			showWindow &&
			"The time is in the time zone of the recurring window below.",
	]
		.filter(Boolean)
		.join(" ");
	const dayLabel = mode === "override" ? inh.label : null;
	const recurrence = bind("recurrence");
	const onRecurrence = (v) => {
		recurrence.onChange(v);
		if (v === "monthly_nth_weekday" && mode !== "override") {
			if (sc.nth === undefined) onChange("schedule", "nth", 1);
			if (sc.weekday === undefined) onChange("schedule", "weekday", 1);
		}
	};
	const who = mode === "override" ? "this host" : "this policy's hosts";
	return (
		<div className="space-y-6">
			<SectionCard
				id={cardId(idPrefix, "schedule")}
				title="Schedule"
				description={`When PatchMon patches ${who} on its own, what it installs, and when runs that people start begin.`}
			>
				<SegmentedField
					wide
					label="Trigger"
					options={TRIGGER_OPTIONS}
					disabled={disabled}
					{...bind("trigger")}
					help="Anything other than manual needs the Manage Patching permission."
				/>
				{triggerDelay && (
					<NumberField
						label={manualDelay ? "Delay, automatic and manual runs" : "Delay"}
						help={
							manualDelay
								? "One number for both: changing it also changes when manual patch runs start."
								: undefined
						}
						min={0}
						max={525600}
						suffix="minutes"
						disabled={disabled}
						{...numberBind("delay_minutes")}
						{...(manualDelay ? ownNumber : {})}
					/>
				)}
				<SegmentedField
					label="Updates to install"
					options={SCOPE_OPTIONS}
					disabled={disabled}
					{...bind("scope")}
				/>
				<SegmentedField
					wide
					label="Manual patch runs start"
					options={MANUAL_START_OPTIONS}
					disabled={disabled}
					{...bind("patch_delay_type")}
					help={manualHelp}
				/>
				{manualDelay && !triggerDelay && (
					<NumberField
						label="Delay of manual runs"
						min={0}
						max={525600}
						suffix="minutes"
						disabled={disabled}
						{...numberBind("delay_minutes")}
						{...ownNumber}
					/>
				)}
				{manualFixed && (
					<TimeField
						label="Manual runs start at"
						disabled={disabled}
						{...bind("fixed_time_utc")}
						inheritHint="Enter a time. It is not inherited when the fixed time is set here."
						value={padTime(sc.fixed_time_utc)}
					/>
				)}
				{manualFixed && !showWindow && (
					<TimezoneField
						label="Time zone"
						disabled={disabled}
						{...bind("timezone")}
					/>
				)}
			</SectionCard>

			{showWindow && (
				<SectionCard
					id={cardId(idPrefix, "recurring")}
					title="Recurring window"
					description={
						sc.trigger === "recurring"
							? "Runs start when the window opens and must start before it closes."
							: "The inherited trigger is a recurring window."
					}
				>
					<SegmentedField
						wide
						label="Repeats"
						options={RECURRENCE_OPTIONS}
						disabled={disabled}
						{...recurrence}
						onChange={onRecurrence}
					/>
					{scope.recurrence === "weekly" && (
						<WeekdayPicker
							value={sc.weekdays}
							disabled={disabled}
							error={errors?.["schedule.weekdays"]}
							hint={mode === "default" ? null : inh.hint("schedule.weekdays")}
							onChange={(v) => onChange("schedule", "weekdays", v)}
						/>
					)}
					{scope.recurrence === "monthly" && (
						<NumberField
							label="Day of the month"
							min={1}
							max={31}
							disabled={disabled}
							help="A day the month does not have, such as 31 in February, means its last day."
							{...numberBind("monthday")}
						/>
					)}
					{scope.dayRecurrence === "monthly_nth_weekday" && (
						<>
							<SegmentedField
								label="Which one"
								options={NTH_OPTIONS}
								disabled={disabled}
								{...bind("nth")}
								inheritLabel={dayLabel}
								help="A fifth weekday the month does not have is skipped that month."
							/>
							<SegmentedField
								label="Weekday"
								options={SHORT_WEEKDAYS}
								disabled={disabled}
								{...bind("weekday")}
								inheritLabel={dayLabel}
							/>
						</>
					)}
					{scope.dayRecurrence === "patch_tuesday" && (
						<NumberField
							label="Days after Patch Tuesday"
							min={0}
							max={27}
							suffix="days"
							disabled={disabled}
							help="Patch Tuesday is the second Tuesday of the month. 7 is the Tuesday after; an offset can carry into the next month."
							{...numberBind("offset_days")}
						/>
					)}
					<TimeField
						label="Window start"
						disabled={disabled}
						value={sc.window_start}
						error={errors?.["schedule.window_start"]}
						inheritHint={inh.hint("schedule.window_start")}
						onChange={(v) => onChange("schedule", "window_start", v)}
					/>
					<NumberField
						label="Window length"
						min={1}
						max={1440}
						suffix="minutes"
						disabled={disabled}
						{...numberBind("window_minutes")}
					/>
					<TimezoneField
						label="Time zone"
						disabled={disabled}
						{...bind("timezone")}
					/>
				</SectionCard>
			)}

			{mode !== "override" && (
				<SectionCard
					id={cardId(idPrefix, "batch")}
					title="Batch"
					description="How many of this policy's hosts patch at the same time. Set on the policy, not per host."
				>
					<NumberField
						label="At most at once"
						min={1}
						max={50}
						suffix="hosts"
						disabled={disabled}
						{...numberBind("max_concurrent")}
					/>
					<NumberField
						label="Stagger starts by"
						min={0}
						max={3600}
						suffix="seconds"
						disabled={disabled}
						{...numberBind("stagger_seconds")}
					/>
				</SectionCard>
			)}
		</div>
	);
};

export const RebootSection = (props) => {
	const { disabled, idPrefix, mode } = props;
	const { bind, numberBind } = bindSection("reboot", props);
	return (
		<SectionCard
			id={cardId(idPrefix, "reboots")}
			title="Reboots"
			description={`Whether a policy run reboots ${mode === "override" ? "this host" : "the host"} afterwards. A host whose policy.yaml forbids reboots is never rebooted.`}
		>
			<SegmentedField
				label="Reboot after patching"
				options={REBOOT_OPTIONS}
				disabled={disabled}
				{...bind("reboot_policy")}
				help="Anything other than never needs the Reboot Hosts permission. Rebooting a Proxmox VE host stops the virtual machines and containers running on it."
			/>
			<NumberField
				label="Start deadline"
				min={0}
				max={1440}
				suffix="minutes"
				disabled={disabled}
				help="An on-available run must start within this time of becoming due (at least 30 minutes)."
				{...numberBind("wait_minutes")}
			/>
		</SectionCard>
	);
};

export const RunOptionsSection = (props) => {
	const { disabled, idPrefix } = props;
	const { bind, numberBind } = bindSection("run_options", props);
	return (
		<SectionCard
			id={cardId(idPrefix, "runOptions")}
			title="Run options"
			description="Package manager clean-up for policy runs on Linux and FreeBSD. Each applies only where the host's policy.yaml allows package clean-up."
		>
			<TriStateField
				label="Remove unused dependencies"
				disabled={disabled}
				{...bind("autoremove")}
			/>
			<TriStateField
				label="Purge configuration of removed packages"
				disabled={disabled}
				{...bind("purge")}
			/>
			<TriStateField
				label="Clean the package cache"
				disabled={disabled}
				{...bind("clean_cache")}
			/>
			<NumberField
				label="Wait for the apt lock"
				min={0}
				max={3600}
				suffix="seconds"
				disabled={disabled}
				{...numberBind("apt_lock_wait_seconds")}
			/>
		</SectionCard>
	);
};

export const IntegrationsSection = (props) => {
	const { disabled, idPrefix, mode, scanStatus } = props;
	const { bind, numberBind } = bindSection("integrations", props);
	return (
		<SectionCard
			id={cardId(idPrefix, "integrations")}
			title="Integrations"
			description={`What ${mode === "override" ? "this host" : "hosts"} should have turned on. A value the host's policy.yaml forbids stays off, and the host shows it as blocked by policy.yaml on host.`}
		>
			<TriStateField
				label="Docker"
				disabled={disabled}
				{...bind("docker_enabled")}
			/>
			<SegmentedField
				label="Compliance scanning"
				options={COMPLIANCE_MODE_OPTIONS}
				disabled={disabled}
				{...bind("compliance_mode")}
			/>
			<NumberField
				label="Compliance scan interval"
				min={60}
				max={10080}
				suffix="minutes"
				disabled={disabled}
				help="For hosts whose compliance scanning is Scheduled: 60 minutes to 7 days, 1440 is a day. Agents get a change without Apply: a few at once, many over up to an hour, so that they do not all scan together."
				{...numberBind("compliance_scan_interval_minutes")}
			/>
			<TriStateField
				label="OpenSCAP"
				disabled={disabled}
				{...bind("openscap_enabled")}
			/>
			<TriStateField
				label="Docker Bench"
				disabled={disabled}
				{...bind("docker_bench_enabled")}
			/>
			<div>
				<TriStateField
					label="CVE scanning"
					disabled={disabled}
					{...bind("vuln_scanning_enabled")}
					help="Turning this on starts a first scan by itself. Windows and FreeBSD hosts are not supported."
				/>
				{scanStatus}
			</div>
		</SectionCard>
	);
};

export const ReportingSection = (props) => {
	const { disabled, idPrefix, mode } = props;
	const { bind, numberBind } = bindSection("reporting", props);
	const who = mode === "override" ? "this host" : "this policy's hosts";
	return (
		<SectionCard
			id={cardId(idPrefix, "reporting")}
			title="Reporting"
			description={`Whether PatchMon raises an alert when the agent of ${who} goes down. Severity and delivery stay in Reporting, under Alert Lifecycle and Event Rules.`}
		>
			<HostDownOffNotice />
			<TriStateField
				label="Host agent down alerts"
				disabled={disabled}
				{...bind("host_down_alerts")}
				help="On has no effect while alerts, or the Host agent down alert type, are turned off for the whole server."
			/>
			<NumberField
				label="Regular check: down after"
				min={1}
				max={86400}
				suffix="seconds"
				disabled={disabled}
				help="Covers the regular check and the WS pill only. A dropped connection raises the alert at once, whatever is set here; to ignore short ones, set Alert delay in Alert Lifecycle."
				{...numberBind("host_down_threshold_seconds")}
			/>
		</SectionCard>
	);
};

export const ApprovalSection = (props) => {
	const { mode, disabled, canManageApprovalRules, idPrefix } = props;
	const { bind: bindRun } = bindSection("schedule", props);
	const { bind } = bindSection("approval", props);
	return (
		<SectionCard
			id={cardId(idPrefix, "approval")}
			title="Approval"
			description="Whether runs wait for someone to approve them, and who may approve."
		>
			<SegmentedField
				label="Before a run starts"
				options={APPROVAL_OPTIONS}
				disabled={disabled}
				{...bindRun("approval")}
				help="Wait for approval holds each run until someone approves it."
			/>
			<div>
				<TriStateField
					label="Four-eyes approval"
					disabled={disabled}
					{...bind("approver_must_differ")}
					help="When on, the person who asked for a run cannot approve it. Runs PatchMon starts itself have no requester."
				/>
				{mode === "override" && (
					<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-300">
						An override can turn this on, but cannot turn it off where the
						host's policy requires it.
					</p>
				)}
				{!canManageApprovalRules && (
					<p className="mt-1 text-xs text-warning-700 dark:text-warning-300">
						Turning this off for hosts that have it needs the "Manage Approval
						Rules" permission.
					</p>
				)}
			</div>
		</SectionCard>
	);
};
