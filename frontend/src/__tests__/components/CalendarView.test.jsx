import { render, screen, waitFor } from "@testing-library/react";
import { createRef } from "react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import CalendarView from "../../components/calendar/CalendarView";
import { viewRange } from "../../components/calendar/calendarModel";

beforeAll(() => {
	if (typeof window.ResizeObserver === "undefined") {
		window.ResizeObserver = class {
			observe() {}
			unobserve() {}
			disconnect() {}
		};
	}
});

describe("CalendarView with FullCalendar", () => {
	it("reports the same month range the page and prefetch request", async () => {
		const onDatesSet = vi.fn();
		const date = new Date(2026, 10, 20);
		render(
			<CalendarView
				ref={createRef()}
				fcView="dayGridMonth"
				initialDate={date}
				events={[
					{
						id: "e1",
						title: "Patch run on web",
						start: new Date(2026, 10, 20, 10).toISOString(),
						color: "#10b981",
						extendedProps: { source: {} },
					},
				]}
				onDatesSet={onDatesSet}
				onEventClick={() => {}}
			/>,
		);
		await waitFor(() => expect(onDatesSet).toHaveBeenCalled());
		const { start, end, title } = onDatesSet.mock.calls.at(-1)[0];
		const expected = viewRange("month", date);
		expect(start.toISOString()).toBe(expected.from);
		expect(end.toISOString()).toBe(expected.to);
		expect(title).toMatch(/November 2026/);
		expect(await screen.findByText("Patch run on web")).toBeInTheDocument();
	});

	it("navigates through the imperative handle", async () => {
		const onDatesSet = vi.fn();
		const ref = createRef();
		render(
			<CalendarView
				ref={ref}
				fcView="dayGridMonth"
				initialDate={new Date(2026, 10, 20)}
				events={[]}
				onDatesSet={onDatesSet}
				onEventClick={() => {}}
			/>,
		);
		await waitFor(() => expect(onDatesSet).toHaveBeenCalled());
		ref.current.next();
		await waitFor(() =>
			expect(onDatesSet.mock.calls.at(-1)[0].title).toMatch(/December 2026/),
		);
	});

	it("switches view when the view prop changes", async () => {
		const onDatesSet = vi.fn();
		const props = {
			initialDate: new Date(2026, 10, 20),
			events: [],
			onDatesSet,
			onEventClick: () => {},
		};
		const { rerender } = render(
			<CalendarView ref={createRef()} fcView="dayGridMonth" {...props} />,
		);
		await waitFor(() => expect(onDatesSet).toHaveBeenCalled());
		rerender(
			<CalendarView ref={createRef()} fcView="timeGridWeek" {...props} />,
		);
		await waitFor(() => {
			const { start, end } = onDatesSet.mock.calls.at(-1)[0];
			expect((end - start) / 86400000).toBeCloseTo(7, 0);
			expect(start.getDay()).toBe(1);
		});
	});

	it("keeps a short overnight event on its start day and uses UK dates", async () => {
		const onDatesSet = vi.fn();
		const { container } = render(
			<CalendarView
				ref={createRef()}
				fcView="listMonth"
				initialDate={new Date(2026, 10, 3)}
				events={[
					{
						id: "w1",
						title: "Overnight window",
						start: new Date(2026, 10, 3, 23, 0).toISOString(),
						end: new Date(2026, 10, 4, 1, 0).toISOString(),
						extendedProps: { source: {} },
					},
				]}
				onDatesSet={onDatesSet}
				onEventClick={() => {}}
			/>,
		);
		await waitFor(() => expect(onDatesSet).toHaveBeenCalled());
		expect(await screen.findAllByText("Overnight window")).toHaveLength(1);
		expect(container.textContent).toMatch(/3 November 2026/);
		expect(container.textContent).not.toMatch(/4 November 2026/);
	});
});
