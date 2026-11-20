import FullCalendar, { useCalendarController } from "@fullcalendar/react";
import dayGridPlugin from "@fullcalendar/react/daygrid";
import listPlugin from "@fullcalendar/react/list";
import classicThemePlugin from "@fullcalendar/react/themes/classic";
import timeGridPlugin from "@fullcalendar/react/timegrid";
import "@fullcalendar/react/skeleton.css";
import "@fullcalendar/react/themes/classic/theme.css";
import "./calendar.css";
import {
	forwardRef,
	useCallback,
	useEffect,
	useImperativeHandle,
	useRef,
} from "react";
import { FIRST_DAY } from "./calendarModel";

const PLUGINS = [classicThemePlugin, dayGridPlugin, timeGridPlugin, listPlugin];
const TIME_FORMAT = { hour: "2-digit", minute: "2-digit", hour12: false };

const CalendarView = forwardRef(
	({ fcView, initialDate, events, onDatesSet, onEventClick }, ref) => {
		const controller = useCalendarController();
		const viewRef = useRef(fcView);

		useImperativeHandle(
			ref,
			() => ({
				prev: () => controller.prev(),
				next: () => controller.next(),
				today: () => controller.today(),
			}),
			[controller],
		);

		useEffect(() => {
			if (viewRef.current === fcView) return;
			viewRef.current = fcView;
			controller.changeView(fcView);
		}, [controller, fcView]);

		const handleDatesSet = useCallback(
			(info) =>
				onDatesSet({
					start: info.start,
					end: info.end,
					title: info.view.title,
					currentStart: info.view.currentStart,
				}),
			[onDatesSet],
		);

		const handleEventClick = useCallback(
			(info) => {
				info.jsEvent?.preventDefault();
				onEventClick(info.event.extendedProps.source, info.el);
			},
			[onEventClick],
		);

		return (
			<div className="pm-calendar h-full">
				<FullCalendar
					controller={controller}
					plugins={PLUGINS}
					initialView={fcView}
					initialDate={initialDate}
					headerToolbar={false}
					timeZone="local"
					firstDay={FIRST_DAY}
					height="100%"
					nowIndicator
					dayMaxEvents
					eventTimeFormat={TIME_FORMAT}
					slotHeaderFormat={TIME_FORMAT}
					events={events}
					datesSet={handleDatesSet}
					eventClick={handleEventClick}
					noEventsContent="Nothing scheduled in this period"
				/>
			</div>
		);
	},
);

CalendarView.displayName = "CalendarView";

export default CalendarView;
