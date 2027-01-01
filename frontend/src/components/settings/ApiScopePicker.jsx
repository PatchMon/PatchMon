import { AlertTriangle, CheckSquare, RefreshCw, Square } from "lucide-react";
import { useId, useRef } from "react";
import {
	describeScopes,
	hasScope,
	isReadAction,
	isRefusedByLimit,
	refusalReason,
	toggleScope,
	withAllReads,
} from "../../utils/apiScopes";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";

const ActionOption = ({
	headingId,
	action,
	checked,
	reason,
	held,
	showReason,
	limited,
	onToggle,
}) => {
	const id = useId();
	const disabled = Boolean(reason) && !held;
	const Icon = checked ? CheckSquare : Square;
	const read = isReadAction(action);
	return (
		<button
			type="button"
			aria-pressed={checked}
			aria-labelledby={`${headingId} ${id}-label${read ? "" : ` ${id}-kind`}`}
			aria-describedby={`${id}-about`}
			disabled={disabled}
			onClick={onToggle}
			className={`flex w-full items-start gap-2 rounded-md px-2 py-2 text-left min-h-[44px] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 ${
				disabled
					? "cursor-not-allowed"
					: "hover:bg-secondary-100 dark:hover:bg-secondary-700"
			}`}
		>
			<Icon
				aria-hidden="true"
				className={`mt-0.5 h-4 w-4 flex-shrink-0 ${
					checked
						? "text-primary-600 dark:text-primary-400"
						: "text-secondary-400"
				} ${disabled ? "opacity-50" : ""}`}
			/>
			<span className="min-w-0 flex-1">
				<span className="flex flex-wrap items-center gap-x-2 gap-y-1">
					<span
						id={`${id}-label`}
						className={`text-sm font-medium ${
							disabled
								? "text-secondary-500 dark:text-secondary-400"
								: "text-secondary-900 dark:text-white"
						}`}
					>
						{action.label}
					</span>
					{!read && (
						<span id={`${id}-kind`} className="badge-warning">
							Write
						</span>
					)}
				</span>
				<span
					id={`${id}-about`}
					className="block text-xs text-secondary-600 dark:text-secondary-300"
				>
					<span className="block">{action.description}</span>
					{reason && showReason && (
						<span className="mt-0.5 block font-medium">{reason}</span>
					)}
					{reason && held && (
						<span className="mt-0.5 block">
							This credential already has it. You can keep or remove it.
						</span>
					)}
					{checked && limited && isRefusedByLimit(action) && (
						<span className="mt-0.5 flex items-start gap-1 font-medium text-warning-700 dark:text-warning-300">
							<AlertTriangle
								aria-hidden="true"
								className="mt-0.5 h-3 w-3 flex-shrink-0"
							/>
							<span className="min-w-0">
								The server will refuse this while the credential is limited to
								host groups.
							</span>
						</span>
					)}
				</span>
			</span>
		</button>
	);
};

const ResourceScopes = ({
	resource,
	scopes,
	storedScopes,
	limited,
	onChange,
}) => {
	const headingId = useId();
	return (
		<section aria-labelledby={headingId} className="py-3 first:pt-0 last:pb-0">
			<h4
				id={headingId}
				className="px-2 text-sm font-semibold text-secondary-900 dark:text-white"
			>
				{resource.label}
			</h4>
			{resource.description && resource.description !== resource.label && (
				<p className="px-2 text-xs text-secondary-600 dark:text-secondary-300">
					{resource.description}
				</p>
			)}
			{!resource.available && (
				<p className="px-2 text-xs font-medium text-secondary-600 dark:text-secondary-300">
					{resource.reason || "Not available on this server."}
				</p>
			)}
			<div className="mt-1 grid grid-cols-1 sm:grid-cols-2 gap-1">
				{resource.actions.map((action) => (
					<ActionOption
						key={action.key}
						headingId={headingId}
						action={action}
						checked={hasScope(scopes, resource.key, action.key)}
						held={hasScope(storedScopes, resource.key, action.key)}
						reason={refusalReason(resource, action)}
						showReason={resource.available}
						limited={limited}
						onToggle={() =>
							onChange(toggleScope(scopes, resource.key, action.key))
						}
					/>
				))}
			</div>
		</section>
	);
};

const ApiScopePicker = ({
	catalogueQuery,
	scopes,
	storedScopes,
	limited,
	onChange,
	required = false,
}) => {
	const titleId = useId();
	const rootRef = useRef(null);
	const catalogue = catalogueQuery.data;
	const { unused } = catalogue
		? describeScopes(scopes, catalogue)
		: { unused: [] };

	const removeUnused = ({ resource, action }) => {
		onChange(toggleScope(scopes, resource, action));
		rootRef.current?.focus();
	};

	return (
		<section
			ref={rootRef}
			tabIndex={-1}
			aria-labelledby={titleId}
			className="focus:outline-none"
		>
			<div className="flex flex-wrap items-center justify-between gap-2 mb-2">
				<h3
					id={titleId}
					className="text-sm font-medium text-secondary-700 dark:text-white"
				>
					Permissions{required && " *"}
				</h3>
				{catalogue && (
					<button
						type="button"
						onClick={() => onChange(withAllReads(scopes, catalogue))}
						className="btn-outline px-3 py-1 min-h-[44px] md:min-h-0"
					>
						Read everything
					</button>
				)}
			</div>
			{catalogueQuery.isPending && (
				<p
					role="status"
					className="flex items-center gap-2 py-2 text-sm text-secondary-600 dark:text-secondary-300"
				>
					<RefreshCw className="h-4 w-4 animate-spin" />
					Loading permissions
				</p>
			)}
			{failedToLoad(catalogueQuery) && (
				<LoadError query={catalogueQuery} what="the permissions" />
			)}
			{catalogue && (
				<>
					<p className="mb-2 text-xs text-secondary-600 dark:text-secondary-300">
						Write: changes something or starts a job. The others only read.
					</p>
					<div className="rounded-md border border-secondary-300 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-900 p-3 divide-y divide-secondary-200 dark:divide-secondary-600">
						{catalogue.map((resource) => (
							<ResourceScopes
								key={resource.key}
								resource={resource}
								scopes={scopes}
								storedScopes={storedScopes}
								limited={limited}
								onChange={onChange}
							/>
						))}
					</div>
				</>
			)}
			{unused.length > 0 && (
				<div className="mt-3 rounded-md border border-secondary-300 dark:border-secondary-600 p-3">
					<h4 className="text-sm font-semibold text-secondary-900 dark:text-white">
						Not used
					</h4>
					<p className="text-xs text-secondary-600 dark:text-secondary-300">
						These older permissions do nothing. Once removed, they cannot be
						added again.
					</p>
					<ul className="mt-2 space-y-1">
						{unused.map((item) => (
							<li
								key={`${item.resource}:${item.action}`}
								className="flex items-center justify-between gap-3"
							>
								<span className="min-w-0 text-sm text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
									{item.label}
								</span>
								<button
									type="button"
									onClick={() => removeUnused(item)}
									aria-label={`Remove ${item.label}`}
									className="btn-outline px-3 py-1 min-h-[44px] md:min-h-0 flex-shrink-0"
								>
									Remove
								</button>
							</li>
						))}
					</ul>
				</div>
			)}
		</section>
	);
};

export default ApiScopePicker;
