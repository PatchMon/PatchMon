import { AlertTriangle } from "lucide-react";
import { useId } from "react";
import {
	canCreateHosts,
	canStartRuns,
	describeScopes,
	hasAnyScope,
	listInWords,
	reachesNoHost,
	resolveGroups,
	riskyAbilities,
} from "../../utils/apiScopes";
import { failedToLoad } from "../../utils/loadErrors";
import ApiScopePicker from "./ApiScopePicker";
import HostGroupLimit from "./HostGroupLimit";

export const scopedCredentialProblem = ({
	catalogueQuery,
	scopes,
	limited,
	groupIds,
	requireScope,
}) => {
	if (failedToLoad(catalogueQuery))
		return "The permissions could not be loaded, so saving is off.";
	if (!catalogueQuery.data) return "The permissions are still loading.";
	if (requireScope && !hasAnyScope(scopes))
		return "Choose at least one permission.";
	if (limited === null)
		return "Choose which hosts it can reach: all hosts, or only some host groups.";
	if (limited && groupIds.length === 0)
		return "Choose at least one host group, or All hosts.";
	return null;
};

const reachText = (limited, groups) => {
	if (limited === null) return "";
	if (!limited) return "It reaches all hosts.";
	if (groups.length === 0) return "No host group is chosen yet.";
	if (reachesNoHost(groups))
		return "All its host groups were deleted, so it reaches no host.";
	const named = groups.filter((g) => g.name).map((g) => g.name);
	return named.length > 0
		? `It reaches only hosts in ${listInWords(named)}.`
		: "It reaches only hosts in the chosen host groups.";
};

const ScopedCredentialFields = ({
	catalogueQuery,
	groupsQuery,
	scopes,
	storedScopes,
	storedGroupIds,
	limited,
	groupIds,
	maxHostsPerDay,
	limitError,
	onChange,
	required,
}) => {
	const maxHostsId = useId();
	const catalogue = catalogueQuery.data;
	const doesNothing =
		!required &&
		catalogue &&
		describeScopes(scopes, catalogue).used.length === 0;
	const risky = riskyAbilities(scopes);
	return (
		<>
			<ApiScopePicker
				catalogueQuery={catalogueQuery}
				scopes={scopes}
				storedScopes={storedScopes}
				limited={limited}
				onChange={(next) => onChange({ scopes: next })}
				required={required}
			/>
			<div aria-live="polite">
				{doesNothing && (
					<p className="text-sm text-warning-700 dark:text-warning-300">
						No permission is chosen, so this credential can do nothing.
					</p>
				)}
			</div>
			{canCreateHosts(scopes) && (
				<div>
					<label htmlFor={maxHostsId} className="label mb-1">
						Max Hosts Per Day
					</label>
					<input
						id={maxHostsId}
						type="number"
						required
						min="1"
						max="1000"
						value={maxHostsPerDay}
						onChange={(e) => onChange({ max_hosts_per_day: e.target.value })}
						aria-describedby={`${maxHostsId}-help`}
						className="input w-28 min-h-[44px] md:min-h-0"
					/>
					<p
						id={`${maxHostsId}-help`}
						className="mt-1 text-xs text-secondary-600 dark:text-secondary-300"
					>
						Limits how many hosts this credential can create through the API
						each day.
					</p>
				</div>
			)}
			<HostGroupLimit
				limited={limited}
				wasLimited={storedGroupIds?.length > 0}
				groupIds={groupIds}
				error={limitError}
				groupsQuery={groupsQuery}
				onLimitedChange={(next) => onChange({ limit_to_groups: next })}
				onGroupIdsChange={(next) => onChange({ allowed_host_group_ids: next })}
			/>
			<div aria-live="polite">
				{risky.length > 0 && (
					<div className="flex items-start gap-2 rounded-md border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30 p-3 text-sm text-warning-800 dark:text-warning-200">
						<AlertTriangle className="mt-0.5 h-4 w-4 flex-shrink-0" />
						<p className="min-w-0 [overflow-wrap:anywhere]">
							<strong>This credential can {listInWords(risky)}.</strong>{" "}
							{reachText(limited, resolveGroups(groupIds, groupsQuery))}
							{canStartRuns(scopes) &&
								" Do not share it with people who approve runs: they could start a run with it and approve that run themselves."}
						</p>
					</div>
				)}
			</div>
		</>
	);
};

export default ScopedCredentialFields;
