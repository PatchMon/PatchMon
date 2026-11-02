import {
	KeyboardSensor,
	MouseSensor,
	TouchSensor,
	useSensor,
	useSensors,
} from "@dnd-kit/core";
import { sortableKeyboardCoordinates, useSortable } from "@dnd-kit/sortable";
import { GripVertical } from "lucide-react";

export const EDIT_CONTROLS_POSITION =
	"absolute -top-3.5 left-1/2 z-20 flex -translate-x-1/2 items-center gap-4";
export const EDIT_CONTROL_BUTTON =
	"relative p-1.5 rounded shadow-sm before:absolute before:-inset-2 before:content-['']";

export const useEditModeSensors = () =>
	useSensors(
		useSensor(MouseSensor, { activationConstraint: { distance: 6 } }),
		useSensor(TouchSensor, {
			activationConstraint: { delay: 200, tolerance: 8 },
		}),
		useSensor(KeyboardSensor, {
			coordinateGetter: sortableKeyboardCoordinates,
		}),
	);

const SortableDashboardCard = ({ card_id, render_card, extra_control }) => {
	const {
		attributes,
		listeners,
		setNodeRef,
		transform,
		transition,
		isDragging,
	} = useSortable({
		id: card_id,
	});

	const x = transform?.x ?? 0;
	const y = transform?.y ?? 0;
	const translateOnly = `translate3d(${Math.round(x)}px, ${Math.round(y)}px, 0)`;
	const style = isDragging
		? { opacity: 0 }
		: {
				transform: translateOnly,
				transition,
				opacity: 1,
				willChange: transform ? "transform" : undefined,
				backfaceVisibility: "hidden",
			};

	const card_name = card_id
		.replace(/([a-z])([A-Z])/g, "$1 $2")
		.replace(/^./, (c) => c.toUpperCase());
	const handle_props = {
		...attributes,
		...listeners,
		"aria-label": `Reorder ${card_name}`,
	};

	return (
		<div
			ref={setNodeRef}
			style={style}
			className="group relative flex h-full min-h-0 flex-col rounded-lg"
		>
			<div className={EDIT_CONTROLS_POSITION}>
				{extra_control}
				<span
					aria-hidden="true"
					className={`${EDIT_CONTROL_BUTTON} bg-secondary-100 text-secondary-500 group-hover:text-primary-600 dark:bg-secondary-700 dark:group-hover:text-primary-300`}
				>
					<GripVertical className="h-5 w-5" />
				</span>
			</div>
			<div
				{...handle_props}
				data-testid={`sortable-card-${card_id}`}
				className="relative flex min-h-0 flex-1 cursor-grab flex-col rounded-lg transition-shadow duration-200 hover:shadow-card-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 active:cursor-grabbing motion-reduce:transition-none dark:hover:shadow-card-hover-dark"
			>
				<div
					aria-hidden="true"
					className="pointer-events-none absolute inset-0 z-10 rounded-lg border-2 border-dashed border-primary-300 transition-colors duration-200 group-hover:border-primary-500 motion-reduce:transition-none dark:border-primary-700 dark:group-hover:border-primary-400"
				/>
				<div
					inert=""
					data-testid={`card-content-${card_id}`}
					className="pointer-events-none min-h-0 flex-1 overflow-auto [&>*]:!h-full [&>*]:!min-h-12"
				>
					{render_card(card_id)}
				</div>
			</div>
		</div>
	);
};

export default SortableDashboardCard;
