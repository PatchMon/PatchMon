import { RefreshCw } from "lucide-react";
import { useOpensSignedIn } from "../../contexts/PortalLinksContext";
import {
	accountLinkErrorText,
	formatBillingDate,
	formatMinorUnits,
} from "../../utils/accountLink";
import { humaniseIdentifier } from "../../utils/humanise";
import { formatLicenceDate } from "../../utils/licenceDisplay";
import { isInvoiceId } from "../../utils/portalOpen";
import TableShell from "../ui/TableShell";
import { LicencePageError } from "./LicencePageState";
import PortalLink from "./PortalLink";
import StaleNotice from "./StaleNotice";

const MAX_PAGE = 100;

const CYCLE_TEXT = { annual: "Billed annually", monthly: "Billed monthly" };

const INVOICE_STATUS = {
	issued: { label: "Issued", className: "badge-primary" },
	part_paid: { label: "Part paid", className: "badge-warning" },
	paid: { label: "Paid", className: "badge-success" },
	overdue: { label: "Overdue", className: "badge-danger" },
	void: { label: "Void", className: "badge-secondary" },
};

const lookup = (table, key) =>
	Object.hasOwn(table, key ?? "") ? table[key] : null;

const Figure = ({ label, value, notes = [] }) => (
	<div className="min-w-0">
		<dt className="text-sm text-secondary-600 dark:text-secondary-300">
			{label}
		</dt>
		<dd className="mt-1 break-words text-base font-medium text-secondary-900 dark:text-white">
			{value}
			{notes.filter(Boolean).map((note) => (
				<span
					key={note}
					className="block text-sm font-normal text-secondary-600 dark:text-secondary-300"
				>
					{note}
				</span>
			))}
		</dd>
	</div>
);

const Renewal = ({ renewsOn, termEnd }) => {
	if (renewsOn !== null) {
		return (
			<Figure
				label="Renews on"
				value={formatBillingDate(renewsOn) ?? "Not available"}
			/>
		);
	}
	// The server sends a missing term end as year 1.
	const ends = Date.parse(termEnd) > 0 ? formatLicenceDate(termEnd) : null;
	return (
		<Figure
			label="Renewal"
			value="Cancelled, will not renew"
			notes={[ends && `End date: ${ends}`]}
		/>
	);
};

const cardText = (card) => {
	const brand = humaniseIdentifier(card.brand) || "Card";
	return card.last4 ? `${brand} ending ${card.last4}` : brand;
};

const cardExpiry = ({ exp_month: month, exp_year: year }) =>
	month >= 1 && month <= 12 && year > 0
		? `Expires ${String(month).padStart(2, "0")}/${year}`
		: null;

const PaymentMethod = ({ card, directDebit }) => {
	if (!card) {
		return (
			<Figure
				label="Payment method"
				value={directDebit ? "Direct Debit" : "None on file"}
			/>
		);
	}
	return (
		<Figure
			label="Payment method"
			value={cardText(card)}
			notes={[
				cardExpiry(card),
				card.status && card.status !== "active"
					? `Card status: ${humaniseIdentifier(card.status)}`
					: null,
				directDebit ? "Direct Debit is also set up" : null,
			]}
		/>
	);
};

const invoiceView = (invoice) => {
	const amount = formatMinorUnits(invoice.amount, invoice.currency);
	const open = invoice.status !== "paid" && invoice.status !== "void";
	const left =
		open && invoice.balance > 0 && invoice.balance !== invoice.amount
			? formatMinorUnits(invoice.balance, invoice.currency)
			: null;
	return {
		number: invoice.number || "No number",
		issued: formatBillingDate(invoice.issue_date) ?? "Not set",
		due: formatBillingDate(invoice.due_date) ?? "Not set",
		amount: amount ?? "Not available",
		note: invoice.mixed
			? "Part of a larger invoice"
			: left && `${left} left to pay`,
		status: lookup(INVOICE_STATUS, invoice.status) ?? {
			label: humaniseIdentifier(invoice.status) || "Unknown",
			className: "badge-secondary",
		},
	};
};

const TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD =
	"px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white";
const NOTE = "block text-xs text-secondary-600 dark:text-secondary-300";

const InvoiceLink = ({ id, number, href, className = "" }) =>
	isInvoiceId(id) && (
		<PortalLink
			href={href}
			screen="invoice"
			reference={id}
			className={`text-sm font-medium text-primary-600 hover:underline dark:text-primary-400 ${className}`}
		>
			Open in portal<span className="sr-only"> for invoice {number}</span>
		</PortalLink>
	);

const InvoiceList = ({ invoices, href }) => {
	const signedIn = useOpensSignedIn("invoice");
	const rows = invoices.map((invoice) => ({
		id: invoice.id,
		...invoiceView(invoice),
	}));
	return (
		<>
			<TableShell className="hidden md:block">
				<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
					<thead className="bg-secondary-50 dark:bg-secondary-700">
						<tr>
							{["Invoice", "Date", "Due", "Amount", "Status"].map((label) => (
								<th key={label} scope="col" className={TH}>
									{label}
								</th>
							))}
							{signedIn && (
								<th scope="col" className={TH}>
									<span className="sr-only">Portal</span>
								</th>
							)}
						</tr>
					</thead>
					<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
						{rows.map((row) => (
							<tr key={row.id}>
								<td className={TD}>{row.number}</td>
								<td className={TD}>{row.issued}</td>
								<td className={TD}>{row.due}</td>
								<td className={TD}>
									{row.amount}
									{row.note && <span className={NOTE}>{row.note}</span>}
								</td>
								<td className={TD}>
									<span className={row.status.className}>
										{row.status.label}
									</span>
								</td>
								{signedIn && (
									<td className={TD}>
										<InvoiceLink id={row.id} number={row.number} href={href} />
									</td>
								)}
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
			<ul className="md:hidden divide-y divide-secondary-200 dark:divide-secondary-600">
				{rows.map((row) => (
					<li key={row.id} className="flex flex-col gap-1 py-3">
						<div className="flex items-start justify-between gap-3">
							<span className="min-w-0 break-words text-sm font-medium text-secondary-900 dark:text-white">
								{row.number}
							</span>
							<span className={`${row.status.className} flex-shrink-0`}>
								{row.status.label}
							</span>
						</div>
						<div className="text-sm text-secondary-900 dark:text-white">
							{row.amount}
							{row.note && <span className={NOTE}>{row.note}</span>}
						</div>
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							Date: {row.issued}. Due: {row.due}.
						</p>
						{signedIn && (
							<InvoiceLink
								id={row.id}
								number={row.number}
								href={href}
								className="inline-flex min-h-[44px] w-fit items-center"
							/>
						)}
					</li>
				))}
			</ul>
		</>
	);
};

const pageCount = (data) =>
	data?.per_page > 0
		? Math.min(Math.max(Math.ceil(data.total / data.per_page), 1), MAX_PAGE)
		: 1;

const Invoices = ({ query, summary, page, onPage, href }) => {
	const { data, error, isFetching } = query;
	const pages = pageCount(data ?? summary);
	const invoices = data?.invoices ?? [];
	return (
		<section
			className="card p-4 sm:p-6 flex flex-col gap-4"
			aria-labelledby="billing-invoices"
			aria-busy={isFetching}
		>
			<h2
				id="billing-invoices"
				className="text-lg font-medium text-secondary-900 dark:text-white"
			>
				Invoices
			</h2>
			{!data && !isFetching && (
				<LicencePageError
					title="Invoices could not be loaded"
					message={accountLinkErrorText(error)}
					onRetry={() => query.refetch()}
				/>
			)}
			{!data && isFetching && (
				<RefreshCw
					className="h-6 w-6 animate-spin text-primary-600"
					aria-label="Loading invoices"
				/>
			)}
			{data && invoices.length === 0 && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					{page === 1 ? "No invoices yet." : "No invoices on this page."}
				</p>
			)}
			{invoices.length > 0 && <InvoiceList invoices={invoices} href={href} />}
			{(pages > 1 || page > 1) && (
				<nav
					aria-label="Invoice pages"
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

const oldestStale = (queries) =>
	queries
		.filter((q) => q.data && (q.data.stale || q.isRefetchError))
		.map((q) => q.data.as_of)
		.sort()[0];

const BillingFigures = ({ link, licenceTermEnd, invoicesHref }) => {
	const { status, summary, invoices, waitMs, refetchBilling, page, setPage } =
		link;
	const { data } = summary;
	const fetching = summary.isFetching || invoices.isFetching;

	if (!data) {
		return !summary.isFetching ? (
			<LicencePageError
				title="Your billing details could not be loaded"
				message={accountLinkErrorText(summary.error)}
				onRetry={refetchBilling}
			/>
		) : (
			<div
				className="page-fallback-delayed flex items-center gap-2"
				role="status"
			>
				<RefreshCw
					className="h-5 w-5 animate-spin text-primary-600"
					aria-hidden="true"
				/>
				<span className="text-sm text-secondary-700 dark:text-secondary-200">
					Loading your billing details
				</span>
			</div>
		);
	}

	const { plan, card, direct_debit: directDebit } = data;
	const staleSince = oldestStale([summary, invoices]);
	const { company } = status.server ?? {};
	const { as } = status.me;
	return (
		<>
			<section
				className="card p-4 sm:p-6 flex flex-col gap-4"
				aria-labelledby="billing-plan"
			>
				<h2
					id="billing-plan"
					className="text-lg font-medium text-secondary-900 dark:text-white"
				>
					Plan and payment
				</h2>
				{staleSince && (
					<StaleNotice
						since={staleSince}
						text="The latest figures cannot be loaded at the moment."
						waitMs={waitMs}
						fetching={fetching}
						onRetry={refetchBilling}
					/>
				)}
				<dl className="grid gap-4 sm:grid-cols-3">
					<Figure
						label="Plan"
						value={plan ? plan.name || "Not available" : "No paid plan"}
						notes={[
							lookup(CYCLE_TEXT, plan?.cycle) ??
								humaniseIdentifier(plan?.cycle),
						]}
					/>
					{plan && (
						<Renewal renewsOn={plan.renews_on} termEnd={licenceTermEnd} />
					)}
					<PaymentMethod card={card} directDebit={directDebit === true} />
				</dl>
				{as && (
					<p className="break-words text-sm text-secondary-600 dark:text-secondary-300">
						Connected as {as}
						{company ? ` for ${company}` : ""}.
					</p>
				)}
			</section>
			<Invoices
				query={invoices}
				summary={data}
				page={page}
				onPage={setPage}
				href={invoicesHref}
			/>
		</>
	);
};

export default BillingFigures;
