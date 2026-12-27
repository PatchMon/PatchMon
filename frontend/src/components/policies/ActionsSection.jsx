import { AlertTriangle } from "lucide-react";
import { SNAPSHOT_DEFAULTS, snapshotAction } from "../../utils/policySettings";
import {
	NumberField,
	SectionCard,
	SegmentedField,
	TriStateField,
} from "./PolicyFields";

const FAILURE_OPTIONS = [
	{ value: "block", label: "Do not patch" },
	{ value: "continue", label: "Patch anyway" },
];

const errorFor = (errors, field) =>
	Object.entries(errors || {}).find(
		([key]) =>
			key.startsWith("actions") &&
			(field ? key.endsWith(field) : !/(on_failure|keep_days)$/.test(key)),
	)?.[1];

const ActionsSection = ({
	settings,
	onActionsChange,
	errors,
	mode,
	disabled,
	inherit,
	idPrefix,
}) => {
	const actions = settings?.actions;
	const action = snapshotAction(actions);
	const value = Array.isArray(actions) ? Boolean(action) : undefined;
	const update = (changes) => {
		const next = { ...SNAPSHOT_DEFAULTS, ...action, ...changes };
		if (next.keep_days === undefined) delete next.keep_days;
		onActionsChange([next]);
	};
	const who = mode === "override" ? "this host" : "each host";
	return (
		<SectionCard
			id={idPrefix ? `${idPrefix}snapshot` : undefined}
			title="Snapshot before patching"
			description={`PatchMon takes a snapshot of ${who} on its hypervisor just before it installs updates, so you can go back if something breaks. Only for virtual machines and containers linked to a hypervisor.`}
		>
			<div className="md:col-span-2">
				<TriStateField
					label="Take a snapshot first"
					value={value}
					disabled={disabled}
					error={errorFor(errors)}
					inheritLabel={inherit.label}
					inheritHint={inherit.actionsHint()}
					onChange={(v) => {
						if (v === undefined) onActionsChange(undefined);
						else if (v) update({});
						else onActionsChange([]);
					}}
					help="Applies to every run that installs updates, whoever or whatever starts it. Dry runs never take a snapshot."
				/>
			</div>
			{action && (
				<>
					<div>
						<SegmentedField
							label="If a snapshot cannot be taken"
							options={FAILURE_OPTIONS}
							value={action.on_failure ?? SNAPSHOT_DEFAULTS.on_failure}
							disabled={disabled}
							error={errorFor(errors, "on_failure")}
							onChange={(v) => update({ on_failure: v })}
							help={
								action.on_failure === "continue"
									? undefined
									: "Nothing is installed on that host, and the run says why."
							}
						/>
						{action.on_failure === "continue" && (
							<p className="mt-1 flex items-start gap-1.5 text-xs text-warning-700 dark:text-warning-300">
								<AlertTriangle className="h-3.5 w-3.5 mt-0.5 flex-shrink-0" />
								Updates are installed with no snapshot to go back to.
							</p>
						)}
					</div>
					<NumberField
						label="Keep the snapshot for"
						min={1}
						max={14}
						suffix="days"
						value={action.keep_days}
						inheritHint={`Left empty, it is kept for ${SNAPSHOT_DEFAULTS.keep_days} days.`}
						disabled={disabled}
						error={errorFor(errors, "keep_days")}
						onChange={(v) => update({ keep_days: v })}
						help="From 1 to 14. PatchMon then deletes it. If the run failed or the host is not healthy after it, it is kept for at least 7 days from then."
					/>
					<p className="md:col-span-2 text-xs text-secondary-600 dark:text-secondary-300">
						<span className="badge-secondary mr-1.5">Beta on clusters</span>
						Tested on virtual nodes only.
					</p>
				</>
			)}
		</SectionCard>
	);
};

export default ActionsSection;
