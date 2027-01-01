import { AlertTriangle } from "lucide-react";
import { useEffect, useId, useRef } from "react";
import { reachesNoHost, resolveGroups } from "../../utils/apiScopes";
import LoadError from "../LoadError";
import { TargetChip, TargetPicker } from "../policies/targets";
import SegmentedControl from "../ui/SegmentedControl";

const HostGroupLimit = ({
	limited,
	wasLimited = false,
	groupIds,
	groupsQuery,
	error,
	onLimitedChange,
	onGroupIdsChange,
}) => {
	const titleId = useId();
	const noteId = useId();
	const errorId = useId();
	const errorRef = useRef(null);

	useEffect(() => {
		if (error) errorRef.current?.scrollIntoView?.({ block: "center" });
	}, [error]);

	const groups = resolveGroups(groupIds, groupsQuery);
	const nameOf = (group) =>
		group.name ?? (group.deleted ? "Deleted group" : "Group (name not loaded)");

	const keepEnterInSearch = (e) => {
		if (e.key === "Enter" && e.target instanceof HTMLInputElement)
			e.preventDefault();
	};

	return (
		<fieldset className="min-w-0" onKeyDown={keepEnterInSearch}>
			<legend
				id={titleId}
				className="mb-1 text-sm font-medium text-secondary-700 dark:text-white"
			>
				Hosts it can reach
			</legend>
			<SegmentedControl
				ariaLabelledby={titleId}
				ariaDescribedby={error ? `${noteId} ${errorId}` : noteId}
				invalid={Boolean(error)}
				value={limited === null ? null : limited ? "groups" : "all"}
				onChange={(value) => onLimitedChange(value === "groups")}
				options={[
					{ value: "all", label: "All hosts" },
					{ value: "groups", label: "Only these host groups" },
				]}
			/>
			<p
				id={noteId}
				className="mt-1 text-xs text-secondary-600 dark:text-secondary-300"
			>
				{limited
					? "The credential sees and changes only hosts in the chosen groups."
					: "All hosts includes hosts you add later."}
			</p>
			{error && (
				<p
					ref={errorRef}
					id={errorId}
					role="alert"
					className="mt-1 text-sm text-danger-600 dark:text-danger-400 [overflow-wrap:anywhere]"
				>
					{error}
				</p>
			)}
			<div aria-live="polite">
				{wasLimited && !limited && (
					<div className="mt-3 flex items-start gap-2 rounded-md border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30 p-3 text-sm text-warning-800 dark:text-warning-200">
						<AlertTriangle className="mt-0.5 h-4 w-4 flex-shrink-0" />
						<p className="min-w-0">
							<strong>You are removing the host group limit.</strong> Once you
							save, this credential reaches all hosts.
						</p>
					</div>
				)}
			</div>
			{limited && (
				<div className="mt-3 space-y-3">
					{groups.length > 0 && (
						<ul
							aria-label="Chosen host groups"
							className="flex flex-wrap gap-2"
						>
							{groups.map((group) => (
								<li key={group.id} className="py-2 md:py-0">
									<TargetChip
										type="group"
										name={nameOf(group)}
										tone={group.deleted ? "predecessor" : undefined}
										onRemove={() =>
											onGroupIdsChange(groupIds.filter((id) => id !== group.id))
										}
									/>
								</li>
							))}
						</ul>
					)}
					{reachesNoHost(groups) && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							All its host groups were deleted, so this credential reaches no
							host.
						</p>
					)}
					{groupsQuery.isError && groupsQuery.data !== undefined && (
						<LoadError query={groupsQuery} what="the host groups" compact />
					)}
					<TargetPicker
						allowHosts={false}
						label="Search host groups"
						picked={groupIds.map((id) => ({ type: "group", id }))}
						onPick={({ id }) => onGroupIdsChange([...groupIds, id])}
					/>
				</div>
			)}
		</fieldset>
	);
};

export default HostGroupLimit;
