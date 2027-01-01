import {
	describeScopes,
	reachesNoHost,
	resolveGroups,
} from "../../utils/apiScopes";

const groupsText = (groups) => {
	const named = groups.filter((g) => g.name).map((g) => g.name);
	const deleted = groups.filter((g) => g.deleted).length;
	const unnamed = groups.length - named.length - deleted;
	return [
		...named,
		unnamed > 0 &&
			`${unnamed} host ${unnamed === 1 ? "group" : "groups"} (names not loaded)`,
		deleted > 0 && `${deleted} deleted ${deleted === 1 ? "group" : "groups"}`,
	]
		.filter(Boolean)
		.join(", ");
};

const ScopedCredentialSummary = ({
	scopes,
	groupIds,
	catalogue,
	groupsQuery,
}) => {
	const { used, unused } = describeScopes(scopes, catalogue);
	const groups = resolveGroups(groupIds, groupsQuery);
	return (
		<dl className="space-y-1 text-sm [overflow-wrap:anywhere]">
			<div>
				<dt className="font-medium text-secondary-900 dark:text-white">
					Permissions
				</dt>
				{used.length === 0 && <dd>None</dd>}
				{used.map((resource) => (
					<dd key={resource.key}>
						{resource.label}: {resource.actions.map((a) => a.label).join(", ")}
					</dd>
				))}
				{unused.length > 0 && (
					<dd>Not used: {unused.map((item) => item.label).join(", ")}</dd>
				)}
			</div>
			<div>
				<dt className="font-medium text-secondary-900 dark:text-white">
					Hosts it can reach
				</dt>
				{groups.length === 0 ? (
					<dd>All hosts</dd>
				) : reachesNoHost(groups) ? (
					<dd className="font-medium text-warning-700 dark:text-warning-300">
						No host. All its host groups were deleted.
					</dd>
				) : (
					<dd>Only host groups: {groupsText(groups)}</dd>
				)}
			</div>
		</dl>
	);
};

export default ScopedCredentialSummary;
