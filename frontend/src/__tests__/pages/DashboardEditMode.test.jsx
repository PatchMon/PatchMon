import { DndContext } from "@dnd-kit/core";
import { SortableContext } from "@dnd-kit/sortable";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import SortableDashboardCard, {
	useEditModeSensors,
} from "../../components/dashboard/SortableDashboardCard";

const Harness = ({ on_drag_start, children }) => {
	const sensors = useEditModeSensors();
	return (
		<DndContext sensors={sensors} onDragStart={on_drag_start}>
			{children}
		</DndContext>
	);
};

const renderCards = ({ extra_control = null, on_drag_start } = {}) =>
	render(
		<Harness on_drag_start={on_drag_start}>
			<SortableContext items={["totalHosts", "hostsNeedingReboot"]}>
				{["totalHosts", "hostsNeedingReboot"].map((id) => (
					<SortableDashboardCard
						key={id}
						card_id={id}
						render_card={() => <button type="button">Inner {id}</button>}
						extra_control={extra_control}
					/>
				))}
			</SortableContext>
		</Harness>,
	);

describe("Dashboard edit mode card", () => {
	it("makes the whole card the drag handle", () => {
		renderCards();
		const card = screen.getByTestId("sortable-card-totalHosts");
		expect(card.className).toContain("cursor-grab");
		expect(card.className).toContain("active:cursor-grabbing");
		expect(card.getAttribute("role")).toBe("button");
		expect(card.getAttribute("tabindex")).toBe("0");
		expect(card.getAttribute("aria-roledescription")).toBe("sortable");
	});

	it("gives each drag handle a distinct accessible name", () => {
		renderCards();
		expect(
			screen.getByTestId("sortable-card-totalHosts").getAttribute("aria-label"),
		).toBe("Reorder Total Hosts");
		expect(
			screen
				.getByTestId("sortable-card-hostsNeedingReboot")
				.getAttribute("aria-label"),
		).toBe("Reorder Hosts Needing Reboot");
	});

	it("keeps card content inert", () => {
		renderCards();
		const content = screen.getByTestId("card-content-totalHosts");
		expect(content.hasAttribute("inert")).toBe(true);
		expect(content.className).toContain("pointer-events-none");
	});

	it("keeps the eye outside the drag element and toggles without dragging", () => {
		const on_toggle = vi.fn();
		const on_drag_start = vi.fn();
		renderCards({
			on_drag_start,
			extra_control: (
				<button type="button" aria-label="Hide card" onClick={on_toggle}>
					eye
				</button>
			),
		});
		const eye = screen.getAllByLabelText("Hide card")[0];
		expect(eye.closest('[role="button"][aria-roledescription]')).toBeNull();
		fireEvent.mouseDown(eye, { clientX: 5, clientY: 5, button: 0 });
		fireEvent.mouseMove(document, { clientX: 40, clientY: 40 });
		fireEvent.mouseUp(document);
		fireEvent.click(eye);
		expect(on_toggle).toHaveBeenCalledTimes(1);
		expect(on_drag_start).not.toHaveBeenCalled();
	});

	it("starts a drag from the card surface only after 6px of movement", () => {
		const on_drag_start = vi.fn();
		renderCards({ on_drag_start });
		const card = screen.getByTestId("sortable-card-totalHosts");
		fireEvent.mouseDown(card, { clientX: 10, clientY: 10, button: 0 });
		fireEvent.mouseMove(document, { clientX: 12, clientY: 12 });
		expect(on_drag_start).not.toHaveBeenCalled();
		fireEvent.mouseMove(document, { clientX: 30, clientY: 30 });
		expect(on_drag_start).toHaveBeenCalledTimes(1);
		fireEvent.mouseUp(document);
	});

	it("renders cards without padding or top-alignment overrides", () => {
		renderCards();
		const card = screen.getByTestId("sortable-card-totalHosts");
		const content = screen.getByTestId("card-content-totalHosts");
		expect(card.parentElement.className).not.toContain("self-start");
		expect(content.className).toContain("!min-h-12");
		expect(card.outerHTML).not.toContain("pl-11");
	});
});
