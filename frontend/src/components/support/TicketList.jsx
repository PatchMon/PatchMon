import { RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { formatDate } from "../../utils/api";
import {
	isTicketReference,
	MAX_TICKET_PAGE,
	readErrorText,
	ticketStatus,
} from "../../utils/supportTickets";
import { LicencePageError } from "../licence/LicencePageState";
import StaleNotice from "../licence/StaleNotice";
import SegmentedControl from "../ui/SegmentedControl";
import TableShell from "../ui/TableShell";
import { ViewHeading } from "./TicketViewParts";

const STATES = [
	{ value: "open", label: "Open" },
	{ value: "all", label: "All" },
];

const TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white";
const TICKET_LINK =
	"break-words font-medium text-primary-600 hover:underline dark:text-primary-400";

const TicketLink = ({ ticket, className = "" }) =>
	isTicketReference(ticket.reference) ? (
		<Link
			to={{ search: `?ticket=${ticket.reference}` }}
			className={`${TICKET_LINK} ${className}`}
		>
			<bdi>{ticket.subject || ticket.reference}</bdi>
		</Link>
	) : (
		<bdi>{ticket.subject}</bdi>
	);

const StatusBadge = ({ status }) => {
	const { label, className } = ticketStatus(status);
	return <span className={`${className} flex-shrink-0`}>{label}</span>;
};

const when = (value) => (value ? formatDate(value) : "Not known");

const Rows = ({ tickets }) => (
	<>
		<TableShell className="hidden md:block">
			<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
				<thead className="bg-secondary-50 dark:bg-secondary-700">
					<tr>
						{["Subject", "Reference", "Status", "Updated"].map((label) => (
							<th key={label} scope="col" className={TH}>
								{label}
							</th>
						))}
					</tr>
				</thead>
				<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
					{tickets.map((ticket) => (
						<tr key={ticket.reference}>
							<td className={TD}>
								<TicketLink ticket={ticket} />
							</td>
							<td className={`${TD} whitespace-nowrap`}>{ticket.reference}</td>
							<td className={`${TD} whitespace-nowrap`}>
								<StatusBadge status={ticket.status} />
							</td>
							<td className={`${TD} whitespace-nowrap`}>
								{when(ticket.updated_at)}
							</td>
						</tr>
					))}
				</tbody>
			</table>
		</TableShell>
		<ul className="md:hidden divide-y divide-secondary-200 dark:divide-secondary-600">
			{tickets.map((ticket) => (
				<li key={ticket.reference} className="flex flex-col gap-1 py-3">
					<div className="flex items-start justify-between gap-3">
						<TicketLink
							ticket={ticket}
							className="inline-flex min-h-[44px] min-w-0 items-center"
						/>
						<StatusBadge status={ticket.status} />
					</div>
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						{ticket.reference}. Updated: {when(ticket.updated_at)}
					</p>
				</li>
			))}
		</ul>
	</>
);

const TicketList = ({ list, state, page, onState, onPage, focus }) => {
	const { data, error, isFetching, isRefetchError, waitMs, refetch } = list;
	const tickets = data?.tickets ?? [];
	const pages =
		data?.per_page > 0
			? Math.min(
					Math.max(Math.ceil(data.total / data.per_page), 1),
					MAX_TICKET_PAGE,
				)
			: 1;
	const old = data && (data.stale || isRefetchError);
	return (
		<section
			className="card p-4 sm:p-6 flex flex-col gap-4"
			aria-labelledby="your-tickets"
			aria-busy={isFetching}
		>
			<div className="flex flex-wrap items-center justify-between gap-3">
				<ViewHeading id="your-tickets" focus={focus}>
					Your tickets
				</ViewHeading>
				<SegmentedControl
					value={state}
					options={STATES}
					onChange={onState}
					ariaLabel="Which tickets to show"
				/>
			</div>
			{old && (
				<StaleNotice
					since={data.as_of}
					text="The latest tickets cannot be loaded at the moment."
					waitMs={waitMs}
					fetching={isFetching}
					onRetry={() => refetch()}
				/>
			)}
			{!data && !isFetching && (
				<LicencePageError
					title="Your tickets could not be loaded"
					message={readErrorText(error, "list")}
					onRetry={() => refetch()}
					retryDisabled={waitMs > 0}
				/>
			)}
			{!data && isFetching && (
				<div role="status" className="page-fallback-delayed">
					<RefreshCw
						className="h-6 w-6 animate-spin text-primary-600"
						aria-hidden="true"
					/>
					<span className="sr-only">Loading your tickets</span>
				</div>
			)}
			{data && tickets.length === 0 && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					{page > 1
						? "No tickets on this page."
						: state === "open"
							? "You have no open tickets for this workspace."
							: "You have no tickets for this workspace yet."}
				</p>
			)}
			{tickets.length > 0 && <Rows tickets={tickets} />}
			{(pages > 1 || page > 1) && (
				<nav
					aria-label="Ticket pages"
					className="flex items-center justify-between gap-3"
				>
					<button
						type="button"
						onClick={() => onPage(page - 1)}
						disabled={page <= 1}
						className="btn-outline min-h-[44px]"
					>
						Previous
					</button>
					<span
						aria-live="polite"
						className="text-sm text-secondary-700 dark:text-white"
					>
						Page {page} of {Math.max(pages, page)}
					</span>
					<button
						type="button"
						onClick={() => onPage(page + 1)}
						disabled={page >= pages}
						className="btn-outline min-h-[44px]"
					>
						Next
					</button>
				</nav>
			)}
		</section>
	);
};

export default TicketList;
