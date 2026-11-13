import { CheckSquare, Square } from "lucide-react";
import {
	APPROVAL_OPTIONS,
	BUILT_IN,
	COMPLIANCE_MODE_OPTIONS,
	NTH_OPTIONS,
	REBOOT_OPTIONS,
	RECURRENCE_OPTIONS,
	SCOPE_OPTIONS,
	scheduleScope,
	TRIGGER_OPTIONS,
	toggleWeekday,
	WEEKDAYS,
} from "../../utils/policySettings";
import {
	FieldError,
	NumberField,
	SectionCard,
	SegmentedField,
	TimeField,
	TimezoneField,
	TriStateField,
} from "./PolicyFields";

export const inheritText = (mode) =>
	mode === "default" ? "Not set" : "Inherit";

export const inheritHint = (mode, path, inheritedLabel) => {
	if (mode === "override") return "Inherit uses the host's policy.";
	if (mode === "policy")
		return inheritedLabel
			? `Inherit uses the Default policy: ${inheritedLabel}.`
			: "Inherit uses the Default policy's value.";
	const builtIn = BUILT_IN[path];
	return builtIn ? `Not set uses the built-in value: ${builtIn}.` : null;
};

const integrationHint = (mode, path) =>
	mode === "default"
		? "Not set leaves hosts as they are."
		: inheritHint(mode, path);

const labelFor = (options, value) =>
	value === undefined || value === null
		? undefined
		: options?.find((o) => o.value === value)?.label;

const useSection = (settings, section, onChange, errors, mode, inherited) => {
	const values = settings?.[section] || {};
	const bind = (key, options) => ({
		value: values[key],
		onChange: (v) => onChange(section, key, v),
		error: errors?.[`${section}.${key}`],
		inheritLabel: inheritText(mode),
		inheritHint: inheritHint(
			mode,
			`${section}.${key}`,
			labelFor(options, inherited?.[key]),
		),
	});
	return { values, bind };
};

const SHORT_WEEKDAYS = WEEKDAYS.map((d) => ({
	value: d.value,
	label: d.short,
	title: d.label,
}));

const WeekdayPicker = ({ value, onChange, error, disabled }) => (
	<fieldset className="md:col-span-2">
		<legend className="block text-sm font-medium text-secondary-700 dark:text-white mb-1">
			Days of the week
		</legend>
		<div className="flex flex-wrap gap-2">
			{WEEKDAYS.map((d) => {
				const on = (value || []).includes(d.value);
				const Icon = on ? CheckSquare : Square;
				return (
					<button
						key={d.value}
						type="button"
						aria-pressed={on}
						disabled={disabled}
						onClick={() => onChange(toggleWeekday(value, d.value))}
						className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] md:min-h-[36px] text-sm disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<Icon
							className={`h-4 w-4 ${on ? "text-primary-600 dark:text-primary-400" : "text-secondary-400"}`}
						/>
						<span>{d.short}</span>
					</button>
				);
			})}
		</div>
		<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-300">
			Leave every day clear to inherit the days.
		</p>
		<FieldError error={error} />
	</fieldset>
);

export const ScheduleSection = ({
	settings,
	onChange,
	errors,
	mode,
	disabled,
	inherited,
}) => {
	const { values: sc, bind } = useSection(
		settings,
		"schedule",
		onChange,
		errors,
		mode,
		inherited,
	);
	const scope = scheduleScope(sc, {
		inherited,
		override: mode === "override",
	});
	const showWindow = scope.trigger === "recurring";
	const dayLabel = () => (mode === "override" ? inheritText(mode) : null);
	const recurrence = bind("recurrence", RECURRENCE_OPTIONS);
	const onRecurrence = (v) => {
		recurrence.onChange(v);
		if (v === "monthly_nth_weekday" && mode !== "override") {
			if (sc.nth === undefined) onChange("schedule", "nth", 1);
			if (sc.weekday === undefined) onChange("schedule", "weekday", 1);
		}
	};
	return (
		<div className="space-y-6">
			<SectionCard
				title="Schedule"
				description="When PatchMon patches this policy's hosts on its own, and what it installs."
			>
				<SegmentedField
					wide
					label="Trigger"
					options={TRIGGER_OPTIONS}
					disabled={disabled}
					{...bind("trigger", TRIGGER_OPTIONS)}
					help="Anything other than manual needs the Manage Patching permission."
				/>
				{scope.trigger === "on_available_delay" && (
					<NumberField
						label="Delay"
						min={0}
						max={525600}
						suffix="minutes"
						disabled={disabled}
						placeholder="Inherit"
						{...bind("delay_minutes")}
					/>
				)}
				<SegmentedField
					label="Updates to install"
					options={SCOPE_OPTIONS}
					disabled={disabled}
					{...bind("scope", SCOPE_OPTIONS)}
				/>
				<SegmentedField
					label="Approval"
					options={APPROVAL_OPTIONS}
					disabled={disabled}
					{...bind("approval", APPROVAL_OPTIONS)}
					help="Wait for approval holds each run until someone approves it."
				/>
			</SectionCard>

			{showWindow && (
				<SectionCard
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
							onChange={(v) => onChange("schedule", "weekdays", v)}
						/>
					)}
					{scope.recurrence === "monthly" && (
						<NumberField
							label="Day of the month"
							min={1}
							max={31}
							disabled={disabled}
							placeholder="Inherit"
							help="A day the month does not have, such as 31 in February, means its last day."
							{...bind("monthday")}
						/>
					)}
					{scope.dayRecurrence === "monthly_nth_weekday" && (
						<>
							<SegmentedField
								label="Which one"
								options={NTH_OPTIONS}
								disabled={disabled}
								{...bind("nth")}
								inheritLabel={dayLabel()}
								help="A fifth weekday the month does not have is skipped that month."
							/>
							<SegmentedField
								label="Weekday"
								options={SHORT_WEEKDAYS}
								disabled={disabled}
								{...bind("weekday")}
								inheritLabel={dayLabel()}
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
							placeholder="0"
							help="Patch Tuesday is the second Tuesday of the month. 7 is the Tuesday after; an offset can carry into the next month."
							{...bind("offset_days")}
						/>
					)}
					<TimeField
						label="Window start"
						disabled={disabled}
						value={sc.window_start}
						error={errors?.["schedule.window_start"]}
						onChange={(v) => onChange("schedule", "window_start", v)}
						help="Leave empty to inherit."
					/>
					<NumberField
						label="Window length"
						min={1}
						max={1440}
						suffix="minutes"
						disabled={disabled}
						placeholder={mode === "default" ? "60" : "Inherit"}
						{...bind("window_minutes")}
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
					title="Batch"
					description="How many of this policy's hosts patch at the same time. Set on the policy, not per host."
				>
					<NumberField
						label="At most at once"
						min={1}
						max={50}
						suffix="hosts"
						disabled={disabled}
						placeholder={mode === "default" ? "5" : "Inherit"}
						{...bind("max_concurrent")}
					/>
					<NumberField
						label="Stagger starts by"
						min={0}
						max={3600}
						suffix="seconds"
						disabled={disabled}
						placeholder={mode === "default" ? "0" : "Inherit"}
						{...bind("stagger_seconds")}
					/>
				</SectionCard>
			)}
		</div>
	);
};

export const RebootSection = ({
	settings,
	onChange,
	errors,
	mode,
	disabled,
}) => {
	const { bind } = useSection(settings, "reboot", onChange, errors, mode);
	return (
		<SectionCard
			title="Reboots"
			description="Whether a policy run reboots the host afterwards. A host whose policy.yaml forbids reboots is never rebooted."
		>
			<SegmentedField
				label="Reboot after patching"
				options={REBOOT_OPTIONS}
				disabled={disabled}
				{...bind("reboot_policy")}
				help="Anything other than never needs the Reboot Hosts permission."
			/>
			<NumberField
				label="Start deadline"
				min={0}
				max={1440}
				suffix="minutes"
				disabled={disabled}
				placeholder={mode === "default" ? "120" : "Inherit"}
				help="An on-available run must start within this time of becoming due (at least 30 minutes). Empty means 2 hours."
				{...bind("wait_minutes")}
			/>
		</SectionCard>
	);
};

export const RunOptionsSection = ({
	settings,
	onChange,
	errors,
	mode,
	disabled,
}) => {
	const { bind } = useSection(settings, "run_options", onChange, errors, mode);
	return (
		<SectionCard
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
				placeholder={mode === "default" ? "Agent default" : "Inherit"}
				{...bind("apt_lock_wait_seconds")}
			/>
		</SectionCard>
	);
};

export const IntegrationsSection = ({
	settings,
	onChange,
	errors,
	mode,
	disabled,
}) => {
	const { bind } = useSection(settings, "integrations", onChange, errors, mode);
	const integ = (key) => ({
		...bind(key),
		inheritHint: integrationHint(mode, `integrations.${key}`),
	});
	return (
		<SectionCard
			title="Integrations"
			description="What hosts should have turned on. A value the host's policy.yaml forbids stays off, and the host shows it as blocked by policy.yaml on host."
		>
			<TriStateField
				label="Docker"
				disabled={disabled}
				{...integ("docker_enabled")}
			/>
			<SegmentedField
				label="Compliance scanning"
				options={COMPLIANCE_MODE_OPTIONS}
				disabled={disabled}
				{...integ("compliance_mode")}
			/>
			<TriStateField
				label="OpenSCAP"
				disabled={disabled}
				{...integ("openscap_enabled")}
			/>
			<TriStateField
				label="Docker Bench"
				disabled={disabled}
				{...integ("docker_bench_enabled")}
			/>
			<TriStateField
				label="CVE scanning"
				disabled={disabled}
				{...integ("vuln_scanning_enabled")}
			/>
		</SectionCard>
	);
};

export const ApprovalSection = ({
	settings,
	onChange,
	errors,
	mode,
	disabled,
	canManageApprovalRules,
}) => {
	const { bind } = useSection(settings, "approval", onChange, errors, mode);
	return (
		<SectionCard
			title="Approval"
			description="Who may approve a run that waits for approval."
		>
			<div className="md:col-span-2">
				<TriStateField
					label="A different person must approve"
					disabled={disabled}
					{...bind("approver_must_differ")}
					help="When on, a different person must approve runs that someone requested. Runs PatchMon starts itself, from a window, an on-available trigger or a rollout ring, can be approved by anyone allowed to approve."
				/>
				{mode === "override" && (
					<p className="mt-2 text-xs text-secondary-500 dark:text-secondary-300">
						An override can turn this on, but cannot turn it off where the
						host's policy requires it.
					</p>
				)}
				{!canManageApprovalRules && (
					<p className="mt-2 text-xs text-warning-700 dark:text-warning-300">
						Turning this off for hosts that have it needs the "Manage Approval
						Rules" permission.
					</p>
				)}
			</div>
		</SectionCard>
	);
};
