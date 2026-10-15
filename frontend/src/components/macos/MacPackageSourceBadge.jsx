import { ExternalLink } from "lucide-react";
import {
	brewMetadata,
	MAC_PACKAGE_SOURCE_LABELS,
	macPackageSource,
	POSSIBLE_APP_STORE_UPDATE_TOOLTIP,
	possibleAppStoreUpdate,
	SELF_UPDATING_TOOLTIP,
} from "../../utils/macosAgent";
import InfoTooltip from "../ui/InfoTooltip";

export const MacPackageSourceBadge = ({ pkg }) => {
	const source = macPackageSource(pkg);
	if (!source) return null;
	return (
		<span
			className={`${source === "app-store" ? "badge-primary" : "badge-secondary"} flex-shrink-0 w-fit`}
		>
			{MAC_PACKAGE_SOURCE_LABELS[source]}
		</span>
	);
};

export const PossibleAppStoreUpdate = ({ pkg, hostRow }) => {
	const version = possibleAppStoreUpdate(pkg, hostRow);
	if (!version) return null;
	return (
		<span className="inline-flex items-center gap-1 text-xs text-secondary-500 dark:text-secondary-300">
			Possible update: {version}
			<InfoTooltip
				content={POSSIBLE_APP_STORE_UPDATE_TOOLTIP}
				label={`About the possible update for ${pkg?.name || "this app"}`}
			/>
		</span>
	);
};

const StatusBadge = ({ className, label, tooltip, interactive }) => (
	<span className="inline-flex items-center gap-1">
		<span className={`${className} flex-shrink-0 w-fit`} title={tooltip}>
			{label}
		</span>
		{interactive && tooltip && (
			<InfoTooltip content={tooltip} label={`About ${label}`} />
		)}
	</span>
);

export const BrewStatusBadges = ({ pkg, hostRow, interactive = false }) => {
	const meta = brewMetadata(pkg, hostRow);
	if (
		!meta.deprecated &&
		!meta.disabled &&
		!meta.autoUpdates &&
		!meta.isDependency
	) {
		return null;
	}
	const reason = meta.deprecationReason
		? `Reason: ${meta.deprecationReason}`
		: undefined;
	return (
		<span className="inline-flex flex-wrap items-center gap-1">
			{meta.disabled ? (
				<StatusBadge
					className="badge-danger"
					label="Disabled"
					tooltip={reason}
					interactive={interactive}
				/>
			) : (
				meta.deprecated && (
					<StatusBadge
						className="badge-warning"
						label="Deprecated"
						tooltip={reason}
						interactive={interactive}
					/>
				)
			)}
			{meta.autoUpdates && (
				<StatusBadge
					className="badge-secondary"
					label="Updates itself"
					tooltip={SELF_UPDATING_TOOLTIP}
					interactive={interactive}
				/>
			)}
			{meta.isDependency && (
				<span className="text-xs text-secondary-500 dark:text-secondary-300">
					Dependency
				</span>
			)}
		</span>
	);
};

export const HomepageLink = ({ pkg, hostRow, compact = false }) => {
	const { homepage } = brewMetadata(pkg, hostRow);
	if (!homepage) return null;
	return (
		<a
			href={homepage}
			target="_blank"
			rel="noopener noreferrer"
			title="Open homepage"
			aria-label={`Open homepage for ${pkg?.name || "this package"}`}
			className={
				compact
					? "flex-shrink-0 inline-flex items-center justify-center min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300"
					: "inline-flex items-center gap-1.5 text-sm text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline min-h-[44px] md:min-h-0"
			}
		>
			<ExternalLink className="h-4 w-4" />
			{!compact && "Homepage"}
		</a>
	);
};
