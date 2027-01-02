import {
	closestCenter,
	DndContext,
	KeyboardSensor,
	PointerSensor,
	useSensor,
	useSensors,
} from "@dnd-kit/core";
import {
	SortableContext,
	sortableKeyboardCoordinates,
	useSortable,
	verticalListSortingStrategy,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import {
	AlertTriangle,
	ArrowDown,
	ArrowUp,
	ChevronRight,
	GripVertical,
	Lock,
} from "lucide-react";
import { Link } from "react-router-dom";
import { scheduleSummary, windowProblems } from "../../utils/policySettings";
import InfoTooltip from "../ui/InfoTooltip";
import TableShell from "../ui/TableShell";

const assignmentText = (p) => {
	if (p.is_default) return "Every other host";
	const n = p.assignment_count ?? 0;
	if (n === 0) return "Not assigned";
	return `${n} ${n === 1 ? "assignment" : "assignments"}`;
};

const windowBadge = (policy, inherited) => {
	const keys = Object.keys(
		windowProblems(
			policy.settings?.schedule,
			policy.is_default ? undefined : inherited,
		),
	);
	if (keys.length === 0) return null;
	if (keys.length === 1 && keys[0] === "schedule.window_start")
		return {
			text: "No start time, opens at midnight",
			title:
				"The recurring window has no start time, so it opens at 00:00. Open the policy to set one.",
		};
	return {
		text: "Window incomplete, never runs",
		title:
			"The recurring window has no repeat or no day set, so it never opens. Open the policy to finish it.",
	};
};

const ScheduleCell = ({ policy, inherited }) => {
	const badge = windowBadge(policy, inherited);
	return (
		<span className="inline-flex flex-wrap items-center gap-1.5">
			{scheduleSummary(policy.settings)}
			{badge && (
				<span className="badge-warning gap-1 w-fit" title={badge.title}>
					<AlertTriangle className="h-3 w-3" aria-hidden="true" />
					{badge.text}
				</span>
			)}
		</span>
	);
};

const MoveButtons = ({ policy, index, count, onMove, busy }) => (
	<div className="flex items-center">
		<button
			type="button"
			onClick={() => onMove(index, index - 1)}
			disabled={index === 0}
			aria-disabled={busy || undefined}
			aria-label={`Move ${policy.name} up`}
			className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-500 dark:text-secondary-300 disabled:opacity-30 disabled:cursor-not-allowed aria-disabled:opacity-30 aria-disabled:cursor-not-allowed min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
		>
			<ArrowUp className="h-4 w-4" />
		</button>
		<button
			type="button"
			onClick={() => onMove(index, index + 1)}
			disabled={index === count - 1}
			aria-disabled={busy || undefined}
			aria-label={`Move ${policy.name} down`}
			className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-500 dark:text-secondary-300 disabled:opacity-30 disabled:cursor-not-allowed aria-disabled:opacity-30 aria-disabled:cursor-not-allowed min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
		>
			<ArrowDown className="h-4 w-4" />
		</button>
	</div>
);

const NameCell = ({ policy }) => (
	<div className="flex items-center gap-1.5 min-w-0">
		<Link
			to={`/policies/${policy.id}`}
			className="text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline truncate"
		>
			{policy.name}
		</Link>
		{policy.is_default && <span className="badge-primary w-fit">Default</span>}
		<InfoTooltip content={policy.description} label={`About ${policy.name}`} />
	</div>
);

const SortableRow = ({
	policy,
	index,
	count,
	onMove,
	canWrite,
	busy,
	inherited,
}) => {
	const {
		attributes,
		listeners,
		setNodeRef,
		setActivatorNodeRef,
		transform,
		transition,
		isDragging,
	} = useSortable({ id: policy.id, disabled: !canWrite || busy });
	const style = {
		transform: CSS.Translate.toString(transform),
		transition,
	};
	return (
		<tr
			ref={setNodeRef}
			style={style}
			className={`hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors ${isDragging ? "opacity-50 relative z-10" : ""}`}
		>
			<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
				<div className="flex items-center gap-1">
					{canWrite && (
						<button
							type="button"
							ref={setActivatorNodeRef}
							{...attributes}
							{...listeners}
							aria-label={`Drag ${policy.name} to reorder`}
							className="p-1 rounded text-secondary-400 hover:bg-secondary-100 dark:hover:bg-secondary-700 cursor-grab active:cursor-grabbing"
						>
							<GripVertical className="h-4 w-4" />
						</button>
					)}
					<span className="text-secondary-500 dark:text-secondary-300 w-6 text-right">
						{index + 1}
					</span>
					{canWrite && (
						<MoveButtons
							policy={policy}
							index={index}
							count={count}
							onMove={onMove}
							busy={busy}
						/>
					)}
				</div>
			</td>
			<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
				<NameCell policy={policy} />
			</td>
			<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
				{policy.priority}
			</td>
			<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
				<ScheduleCell policy={policy} inherited={inherited} />
			</td>
			<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
				{assignmentText(policy)}
			</td>
			<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-right">
				<Link
					to={`/policies/${policy.id}`}
					aria-label={`Open ${policy.name}`}
					className="inline-flex p-1 rounded text-secondary-400 hover:bg-secondary-100 dark:hover:bg-secondary-700"
				>
					<ChevronRight className="h-4 w-4" />
				</Link>
			</td>
		</tr>
	);
};

const DefaultRow = ({ policy }) => (
	<tr className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors">
		<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
			<span className="inline-flex items-center gap-1 text-secondary-500 dark:text-secondary-300">
				<Lock className="h-4 w-4" aria-hidden="true" />
				Last
			</span>
		</td>
		<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
			<NameCell policy={policy} />
		</td>
		<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-500 dark:text-secondary-300">
			Fallback
		</td>
		<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
			<ScheduleCell policy={policy} />
		</td>
		<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
			{assignmentText(policy)}
		</td>
		<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-right">
			<Link
				to={`/policies/${policy.id}`}
				aria-label={`Open ${policy.name}`}
				className="inline-flex p-1 rounded text-secondary-400 hover:bg-secondary-100 dark:hover:bg-secondary-700"
			>
				<ChevronRight className="h-4 w-4" />
			</Link>
		</td>
	</tr>
);

const PolicyList = ({ policies, canWrite, onReorder, busy }) => {
	const ordered = policies.filter((p) => !p.is_default);
	const defaults = policies.filter((p) => p.is_default);
	const inherited = defaults[0]?.settings?.schedule;
	const sensors = useSensors(
		useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
		useSensor(KeyboardSensor, {
			coordinateGetter: sortableKeyboardCoordinates,
		}),
	);
	const onMove = (from, to) => {
		if (busy || to < 0 || to >= ordered.length) return;
		onReorder(from, to);
	};
	const onDragEnd = ({ active, over }) => {
		if (!over || active.id === over.id) return;
		const from = ordered.findIndex((p) => p.id === active.id);
		const to = ordered.findIndex((p) => p.id === over.id);
		if (from >= 0 && to >= 0) onMove(from, to);
	};

	const nameOf = (id) => ordered.find((p) => p.id === id)?.name ?? "policy";
	const positionOf = (id) => ordered.findIndex((p) => p.id === id) + 1;
	const announcements = {
		onDragStart: ({ active }) =>
			`Picked up ${nameOf(active.id)}, position ${positionOf(active.id)} of ${ordered.length}.`,
		onDragOver: ({ active, over }) =>
			over
				? `${nameOf(active.id)} is over position ${positionOf(over.id)} of ${ordered.length}.`
				: `${nameOf(active.id)} is not over a position.`,
		onDragEnd: ({ active, over }) =>
			over
				? `${nameOf(active.id)} dropped at position ${positionOf(over.id)} of ${ordered.length}.`
				: `${nameOf(active.id)} dropped.`,
		onDragCancel: ({ active }) => `Moving ${nameOf(active.id)} was cancelled.`,
	};

	return (
		<>
			<DndContext
				sensors={sensors}
				collisionDetection={closestCenter}
				onDragEnd={onDragEnd}
				accessibility={{
					announcements,
					screenReaderInstructions: {
						draggable:
							"To reorder a policy, press Space or Enter to pick it up, use the arrow keys to move it, then press Space or Enter to drop it, or Escape to cancel.",
					},
				}}
			>
				<TableShell className="hidden md:block card">
					<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
						<thead className="bg-secondary-50 dark:bg-secondary-700">
							<tr>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Order
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Name
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Priority
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Schedule
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Applies to
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									<span className="sr-only">Open</span>
								</th>
							</tr>
						</thead>
						<SortableContext
							items={ordered.map((p) => p.id)}
							strategy={verticalListSortingStrategy}
						>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{ordered.map((p, i) => (
									<SortableRow
										key={p.id}
										policy={p}
										index={i}
										count={ordered.length}
										onMove={onMove}
										canWrite={canWrite}
										busy={busy}
										inherited={inherited}
									/>
								))}
								{defaults.map((p) => (
									<DefaultRow key={p.id} policy={p} />
								))}
							</tbody>
						</SortableContext>
					</table>
				</TableShell>
			</DndContext>
			<ol className="md:hidden flex flex-col gap-3" data-glass-table>
				{[...ordered, ...defaults].map((p, i) => (
					<li key={p.id} className="card p-4 space-y-2">
						<div className="flex items-start justify-between gap-2">
							<div className="min-w-0">
								<div className="flex items-center gap-2">
									<span className="text-xs text-secondary-500 dark:text-secondary-300">
										{p.is_default ? "Last" : `${i + 1}.`}
									</span>
									<Link
										to={`/policies/${p.id}`}
										className="text-base font-semibold text-secondary-900 dark:text-white truncate hover:underline"
									>
										{p.name}
									</Link>
									{p.is_default && (
										<span className="badge-primary w-fit">Default</span>
									)}
								</div>
								<p className="text-sm text-secondary-500 dark:text-secondary-300">
									<ScheduleCell policy={p} inherited={inherited} />
								</p>
								<p className="text-sm text-secondary-500 dark:text-secondary-300">
									{assignmentText(p)}
									{!p.is_default && `, priority ${p.priority}`}
								</p>
							</div>
							{canWrite && !p.is_default && (
								<MoveButtons
									policy={p}
									index={i}
									count={ordered.length}
									onMove={onMove}
									busy={busy}
								/>
							)}
						</div>
					</li>
				))}
			</ol>
		</>
	);
};

export default PolicyList;
