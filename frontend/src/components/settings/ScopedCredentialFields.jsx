import { AlertTriangle } from "lucide-react";
import {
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
	if (limited && groupIds.length === 0)
		return "Choose at least one host group, or All hosts.";
	return null;
};

const reachText = (limited, groups) => {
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
	onChange,
	required,
}) => {
	const risky = riskyAbilities(scopes);
	return (
		<>
			<ApiScopePicker
				catalogueQuery={catalogueQuery}
				scopes={scopes}
				storedScopes={storedScopes}
				onChange={(next) => onChange({ scopes: next })}
				required={required}
			/>
			<HostGroupLimit
				limited={limited}
				wasLimited={storedGroupIds?.length > 0}
				groupIds={groupIds}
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
						</p>
					</div>
				)}
			</div>
		</>
	);
};

export default ScopedCredentialFields;
