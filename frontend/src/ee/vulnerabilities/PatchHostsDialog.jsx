import { useQuery } from "@tanstack/react-query";
import { Wrench } from "lucide-react";
import { useId, useState } from "react";
import { useAllHosts } from "../../hooks/useAllHosts";
import { hostGroupsQuery } from "../../queries/pageQueries";
import { hostGroupsAPI } from "../../utils/api";
import NoticeDialog from "./NoticeDialog";
import { MAX_RUN_HOSTS, narrowTarget } from "./patchTarget";
import { ErrorPanel, SELECT_CLASS } from "./shared";

const count = (n) => n.toLocaleString("en-GB");
const hostsText = (n) => (n === 1 ? "1 host" : `${count(n)} hosts`);

const UNGROUPED = "ungrouped";
const UNGROUPED_HOSTS = { group: UNGROUPED, sort: "hostname", order: "asc" };

const resultText = (n, ungrouped) => {
	const place = ungrouped ? "in no group" : "in this group";
	if (n === 0) return `None of these hosts is ${place}.`;
	if (n > MAX_RUN_HOSTS)
		return ungrouped
			? `${count(n)} of these hosts are in no group. That is still too many: put some of them in groups on the Hosts page.`
			: `This group has ${count(n)} of these hosts. That is still too many: choose a smaller group.`;
	return `${hostsText(n)} ${place}. The others are not patched now.`;
};

const PatchHostsDialog = ({ target, onClose, onPatch }) => {
	const selectId = useId();
	const [group, setGroup] = useState("");
	const groupsQ = useQuery(hostGroupsQuery);
	const membersQ = useQuery({
		queryKey: ["hostGroups", group, "hosts"],
		queryFn: () => hostGroupsAPI.getHosts(group).then((r) => r.data),
		enabled: Boolean(group) && group !== UNGROUPED,
	});
	const ungrouped = group === UNGROUPED;
	const ungroupedQ = useAllHosts(UNGROUPED_HOSTS, ungrouped);
	const groups = groupsQ.data ?? [];
	const members = ungrouped
		? ungroupedQ.complete && ungroupedQ.items
		: group && membersQ.data;
	const narrowed = members
		? narrowTarget(target, new Set(members.map((h) => h.id)))
		: null;
	const n = narrowed?.presetHosts.length ?? 0;
	const loading = groupsQ.data ? (ungrouped ? ungroupedQ : membersQ) : groupsQ;
	const error = !members && loading.error;

	return (
		<NoticeDialog
			title={`This needs ${hostsText(target.presetHosts.length)}; one run takes ${count(MAX_RUN_HOSTS)}`}
			onClose={onClose}
		>
			<div className="px-6 py-4 space-y-3 text-sm text-secondary-700 dark:text-secondary-200">
				<p>
					Choose a host group to patch its hosts first. Then come back for the
					next group.
				</p>
				{error ? (
					<ErrorPanel
						error={loading.error}
						onRetry={loading.refetch}
						title="Could not load the host groups"
					/>
				) : groupsQ.data && groups.length === 0 ? (
					<p>
						There are no host groups yet. Put your hosts in groups on the Hosts
						page, or choose fewer actions.
					</p>
				) : (
					<div>
						<label htmlFor={selectId} className="label">
							Host group
						</label>
						<select
							id={selectId}
							className={`${SELECT_CLASS} sm:w-full`}
							value={group}
							onChange={(e) => setGroup(e.target.value)}
							disabled={!groupsQ.data}
						>
							<option value="" disabled>
								{groupsQ.data ? "Choose a group" : "Loading groups"}
							</option>
							<option value={UNGROUPED}>Ungrouped</option>
							{groups.map((g) => (
								<option key={g.id} value={g.id}>
									{g.name}
								</option>
							))}
						</select>
					</div>
				)}
				<p aria-live="polite">
					{group &&
						!error &&
						(narrowed ? resultText(n, ungrouped) : "Counting hosts")}
				</p>
			</div>
			<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-wrap justify-end gap-2">
				<button
					type="button"
					onClick={onClose}
					className="btn-outline min-h-[44px] sm:min-h-0"
				>
					Cancel
				</button>
				<button
					type="button"
					onClick={() =>
						onPatch({
							...narrowed,
							leftOut: target.presetHosts.length - n,
						})
					}
					disabled={n === 0 || n > MAX_RUN_HOSTS}
					className="btn-primary gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
				>
					<Wrench className="h-4 w-4" />
					{n > 0 && n <= MAX_RUN_HOSTS ? `Patch ${hostsText(n)}` : "Patch"}
				</button>
			</div>
		</NoticeDialog>
	);
};

export default PatchHostsDialog;
