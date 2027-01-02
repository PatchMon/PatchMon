import { useQuery } from "@tanstack/react-query";
import { Columns } from "lucide-react";
import { useMemo, useState } from "react";
import ColumnSettingsModal from "../../components/ui/ColumnSettingsModal";
import { hostGroupsQuery, hostNamesQuery } from "../../queries/pageQueries";
import { hostGroupsAPI } from "../../utils/api";
import { FIX_FILTER_STATES, fixLabel } from "./fixState";
import { SELECT_CLASS } from "./shared";
import { SEVERITIES, SEVERITY_META } from "./vulnUtils";

const SEVERAL = "~several";

const severityLabel = (s) => SEVERITY_META[s]?.label ?? s;

export const SEVERITY_OPTIONS = SEVERITIES.map((value) => ({ value }));

export const severityFilter = (params, options = SEVERITY_OPTIONS) => ({
	kind: "list",
	options,
	selected: params.list("severity"),
	active: params.list("severity").length > 0,
	labelFor: severityLabel,
	onChange: (severity) => params.set({ severity }),
	onClear: () => params.set({ severity: null }),
});

export const listFilter = (params, key, options, labelFor) => ({
	kind: "list",
	options: options.map((value) => ({ value })),
	selected: params.list(key),
	active: params.list(key).length > 0,
	labelFor,
	onChange: (values) => params.set({ [key]: values }),
	onClear: () => params.set({ [key]: null }),
});

export const ListSelect = ({
	label,
	values,
	all,
	options,
	onChange,
	className = "",
}) => {
	const listed =
		values.length === 1 && options.some((o) => o.value === values[0]);
	const value = values.length === 0 ? "all" : listed ? values[0] : SEVERAL;
	return (
		<select
			className={`${SELECT_CLASS} sm:h-9 sm:py-0 ${className}`}
			value={value}
			onChange={(e) =>
				onChange(e.target.value === "all" ? null : e.target.value)
			}
			aria-label={label}
		>
			<option value="all">{all}</option>
			{value === SEVERAL && (
				<option value={SEVERAL} disabled>
					{values.length} chosen
				</option>
			)}
			{options.map((o) => (
				<option key={o.value} value={o.value}>
					{o.label}
				</option>
			))}
		</select>
	);
};

export const SeveritySelect = ({ params, unknown = false }) => (
	<ListSelect
		label="Severity"
		all="All severities"
		values={params.list("severity")}
		options={[...SEVERITIES, ...(unknown ? ["unknown"] : [])].map((value) => ({
			value,
			label: severityLabel(value),
		}))}
		onChange={(severity) => params.set({ severity })}
	/>
);

export const FixSelect = ({ params, param = "status" }) => (
	<ListSelect
		label="Fix"
		className="sm:max-w-[9.5rem]"
		all="Any fix status"
		values={params.list(param)}
		options={FIX_FILTER_STATES.map((value) => ({
			value,
			label: fixLabel(value),
		}))}
		onChange={(value) => params.set({ [param]: value })}
	/>
);

const nameOf = (h) => h.friendly_name || h.hostname || h.id;

export const HostScopeSelect = ({
	params,
	all = "All hosts and groups",
	className = "sm:max-w-[13rem]",
}) => {
	const { data: groups = [] } = useQuery(hostGroupsQuery);
	const { data: hosts = [] } = useQuery(hostNamesQuery);
	const group = params.get("group_id");
	const host = params.get("host_id");
	const value = group ? `g:${group}` : host ? `h:${host}` : "all";
	const known =
		value === "all" ||
		groups.some((g) => g.id === group) ||
		hosts.some((h) => h.id === host);
	return (
		<select
			className={`${SELECT_CLASS} sm:h-9 sm:py-0 ${className}`}
			value={value}
			onChange={(e) => {
				const [kind, id] = [e.target.value[0], e.target.value.slice(2)];
				params.set({
					group_id: kind === "g" ? id : null,
					host_id: kind === "h" ? id : null,
				});
			}}
			aria-label="Hosts and groups"
		>
			<option value="all">{all}</option>
			{!known && (
				<option value={value}>
					{group ? "Selected group" : "Selected host"}
				</option>
			)}
			{groups.length > 0 && (
				<optgroup label="Groups">
					{groups.map((g) => (
						<option key={g.id} value={`g:${g.id}`}>
							{g.name}
						</option>
					))}
				</optgroup>
			)}
			{hosts.length > 0 && (
				<optgroup label="Hosts">
					{hosts.map((h) => (
						<option key={h.id} value={`h:${h.id}`}>
							{nameOf(h)}
						</option>
					))}
				</optgroup>
			)}
		</select>
	);
};

export const hostScopeOf = (host_id, group_id) =>
	host_id || group_id
		? { host_id: host_id || undefined, group_id: group_id || undefined }
		: undefined;

export const useHostScope = (params) => {
	const group = params.get("group_id");
	const host = params.get("host_id");
	const members = useQuery({
		queryKey: ["hostGroups", group, "hosts"],
		queryFn: () => hostGroupsAPI.getHosts(group).then((r) => r.data),
		enabled: Boolean(group),
		staleTime: 60 * 1000,
	});
	const ids = useMemo(() => {
		if (group)
			return members.data ? new Set(members.data.map((h) => h.id)) : null;
		return host ? new Set([host]) : null;
	}, [group, host, members.data]);
	if (group) {
		return {
			ids,
			isLoading: members.isLoading,
			error: members.error,
			refetch: members.refetch,
		};
	}
	return { ids, isLoading: false };
};

export const ROW_BUTTON =
	"px-2.5 py-0 h-7 min-h-[44px] sm:min-h-[28px] text-xs whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed";

export const toggleKeys = (setChosen) => (keys, on) =>
	setChosen((prev) => {
		const next = new Set(prev);
		for (const k of keys) {
			if (on) next.add(k);
			else next.delete(k);
		}
		return next;
	});

export const FilterToggle = ({ on, onClick, children }) => (
	<button
		type="button"
		onClick={onClick}
		aria-pressed={on}
		className={`btn-outline px-2.5 py-0 min-h-[44px] sm:min-h-0 sm:h-9 text-sm whitespace-nowrap ${
			on ? "ring-2 ring-primary-500 bg-primary-50 dark:bg-primary-900/20" : ""
		}`}
	>
		{children}
	</button>
);

export const ColumnsButton = ({ choice, iconOnly = false }) => {
	const [open, setOpen] = useState(false);
	return (
		<>
			<button
				type="button"
				onClick={() => setOpen(true)}
				aria-label="Columns"
				className="btn-outline hidden md:inline-flex gap-2 px-2.5 h-9 text-sm"
			>
				<Columns className="h-4 w-4 flex-shrink-0" />
				{!iconOnly && <span className="hidden xl:inline">Columns</span>}
			</button>
			{open && (
				<ColumnSettingsModal
					columns={choice.all}
					onClose={() => setOpen(false)}
					onToggle={choice.toggle}
					onReorder={choice.reorder}
					onReset={choice.reset}
				/>
			)}
		</>
	);
};

export const ClearFilters = ({ show, onClear }) =>
	show ? (
		<button
			type="button"
			onClick={onClear}
			className="text-sm font-medium text-primary-600 dark:text-primary-400 hover:underline min-h-[44px] sm:min-h-0 px-1 whitespace-nowrap"
		>
			Clear filters
		</button>
	) : null;
