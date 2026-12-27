import { Package } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import { packageDetailPath } from "../utils/packageLinks";
import { unlistedAffectedCount } from "../utils/patchRun";

const COLLAPSE_THRESHOLD = 2;

function PackageName({ name, packageIds, className = "", onClick }) {
	const to = packageDetailPath(name, packageIds);
	if (!to) {
		return (
			<span
				className={className}
				title={`${name} (not in the package inventory)`}
			>
				{name}
			</span>
		);
	}
	return (
		<Link
			to={to}
			className={`text-primary-600 dark:text-primary-400 hover:underline ${className}`}
			onClick={onClick}
		>
			{name}
		</Link>
	);
}

/**
 * Renders a list of package names. When count > COLLAPSE_THRESHOLD, shows
 * "firstPackage + N more" with expandable full list. Each package links to its
 * detail page; with packageIds, only names in the inventory are linked, by ID.
 */
export function PackageNameList({
	packages,
	packageIds,
	className = "",
	showIcon = true,
}) {
	const [expanded, setExpanded] = useState(false);

	if (!packages || packages.length === 0) return null;
	const showCollapsed = packages.length > COLLAPSE_THRESHOLD && !expanded;
	const first = packages[0];
	const restCount = packages.length - 1;

	return (
		<span className={`flex items-center gap-1 flex-wrap ${className}`}>
			{showIcon && <Package className="h-4 w-4 shrink-0" />}
			{showCollapsed ? (
				<>
					<PackageName name={first} packageIds={packageIds} />
					<button
						type="button"
						onClick={() => setExpanded(true)}
						className="text-primary-600 dark:text-primary-400 hover:underline font-medium"
					>
						+ {restCount} more
					</button>
				</>
			) : (
				packages.map((pkg, i) => (
					<span key={pkg}>
						{i > 0 && ", "}
						<PackageName name={pkg} packageIds={packageIds} />
					</span>
				))
			)}
		</span>
	);
}

/**
 * Single-line, fixed-height summary of a patch run's packages. Used in table
 * rows and mobile cards where the full list would make rows inconsistently
 * tall. Full package detail lives on the run detail page.
 *
 * - patch_all            → "Patch all"
 * - patch_package (1)    → linked package name
 * - patch_package (N>1)  → "<first> +N more" (full list in tooltip)
 */
export function CompactPackageSummary({ run, className = "" }) {
	if (run.patch_type !== "patch_package") {
		return (
			<span
				className={`flex items-center gap-1.5 text-sm text-secondary-900 dark:text-white min-w-0 max-w-full ${className}`}
			>
				<Package className="h-4 w-4 text-secondary-400 dark:text-secondary-500 shrink-0" />
				<span className="truncate">Patch all</span>
			</span>
		);
	}

	const requested =
		Array.isArray(run.package_names) && run.package_names.length > 0
			? run.package_names
			: run.package_name
				? [run.package_name]
				: [];

	if (requested.length === 0) {
		return (
			<span
				className={`flex items-center gap-1.5 text-sm text-secondary-500 dark:text-secondary-400 min-w-0 max-w-full ${className}`}
			>
				<Package className="h-4 w-4 shrink-0" />
				<span className="truncate">-</span>
			</span>
		);
	}

	const first = requested[0];
	const restCount = requested.length - 1;
	const fullList = requested.join(", ");

	return (
		<span
			className={`flex items-center gap-1.5 text-sm text-secondary-900 dark:text-white min-w-0 max-w-full ${className}`}
			title={fullList}
		>
			<Package className="h-4 w-4 text-secondary-400 dark:text-secondary-500 shrink-0" />
			<PackageName
				name={first}
				packageIds={run.package_ids}
				className="min-w-0 flex-1 truncate"
				onClick={(e) => e.stopPropagation()}
			/>
			{restCount > 0 && (
				<span className="text-xs font-medium text-secondary-500 dark:text-secondary-400 shrink-0">
					+{restCount} more
				</span>
			)}
		</span>
	);
}

/**
 * Displays package list for a patch run. Shows requested packages with optional
 * expandable dependencies. Uses "first + N more" when many packages.
 */
export function PackageListDisplay({ run }) {
	if (run.patch_type !== "patch_package") {
		return "Patch all";
	}

	const requested =
		Array.isArray(run.package_names) && run.package_names.length > 0
			? run.package_names
			: run.package_name
				? [run.package_name]
				: [];
	const requestedSet = new Set(requested.map((n) => n.toLowerCase()));

	const extraDeps =
		run.packages_affected?.filter((p) => !requestedSet.has(p.toLowerCase())) ||
		[];

	const extraCount = extraDeps.length + unlistedAffectedCount(run);

	if (requested.length === 0) {
		return " -";
	}

	return (
		<span className="flex flex-col gap-0.5">
			<PackageNameList packages={requested} packageIds={run.package_ids} />
			{extraDeps.length > 0 && (
				<span className="text-xs text-amber-600 dark:text-amber-400 flex items-center gap-1 flex-wrap">
					(+ {extraCount} dep{extraCount !== 1 ? "s" : ""}:{" "}
					<PackageNameList
						packages={extraDeps}
						packageIds={run.package_ids}
						showIcon={false}
					/>
					)
				</span>
			)}
		</span>
	);
}
