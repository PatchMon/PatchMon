import FullCalendar, { useCalendarController } from "@fullcalendar/react";
import dayGridPlugin from "@fullcalendar/react/daygrid";
import listPlugin from "@fullcalendar/react/list";
import enGbLocale from "@fullcalendar/react/locales/en-gb";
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
import { FIRST_DAY, kindInfo, NEXT_DAY_THRESHOLD } from "./calendarModel";

const PLUGINS = [classicThemePlugin, dayGridPlugin, timeGridPlugin, listPlugin];
const TIME_FORMAT = { hour: "2-digit", minute: "2-digit", hour12: false };

export const renderMonthEvent = (info) => {
	if (info.view?.type !== "dayGridMonth") return true;
	const short = kindInfo(info.event.extendedProps?.source?.kind).short;
	if (!short) return true;
	return (
		<>
			{info.timeText && <div className={info.timeClass}>{info.timeText}</div>}
			<div className={info.titleClass} title={info.event.title}>
				<span aria-hidden="true">{short}</span>
				<span className="sr-only">{info.event.title}</span>
			</div>
		</>
	);
};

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
					locale={enGbLocale}
					firstDay={FIRST_DAY}
					nextDayThreshold={NEXT_DAY_THRESHOLD}
					height="100%"
					nowIndicator
					dayMaxEvents
					eventTimeFormat={TIME_FORMAT}
					eventContent={renderMonthEvent}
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
