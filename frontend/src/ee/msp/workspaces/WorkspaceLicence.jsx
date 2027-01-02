import { useQuery } from "@tanstack/react-query";
import { BadgeCheck } from "lucide-react";
import ErrorPanel from "../../../components/ErrorPanel";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
} from "../../../queries/pageQueries";
import { moduleStatePresent } from "../../../utils/license";
import { providedByText } from "../fleet/providedText";
import { LoadingBlock } from "../vulnParts";

const PROVIDER_MODULES = ["msp", "msp_clients"];

const WorkspaceLicence = () => {
	const {
		data: entitlements,
		error,
		refetch,
	} = useQuery(licenseEntitlementsQuery);
	const { data: status, isPending } = useQuery(licenseStatusQuery);
	if (!entitlements && error) {
		return (
			<ErrorPanel
				title="Could not load the licence"
				error={error}
				onRetry={refetch}
			/>
		);
	}
	if (!entitlements || isPending) return <LoadingBlock />;
	const included = (entitlements.catalogue ?? [])
		.filter(
			({ key }) =>
				!PROVIDER_MODULES.includes(key) &&
				moduleStatePresent(entitlements.modules?.[key]),
		)
		.map(({ key, label }) => label ?? key);
	return (
		<div className="card flex flex-col gap-4 p-4 sm:p-6">
			<h2 className="flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white">
				<BadgeCheck className="h-5 w-5 text-primary-600" aria-hidden="true" />
				{providedByText(status?.provided_by)}
			</h2>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Ask them about it: what is included, billing and support. There is
				nothing to install or to pay here.
			</p>
			{included.length > 0 && (
				<div>
					<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
						Included
					</h3>
					<ul className="mt-1 list-disc pl-5 text-sm text-secondary-700 dark:text-secondary-200">
						{included.map((label) => (
							<li key={label}>{label}</li>
						))}
					</ul>
				</div>
			)}
		</div>
	);
};

export default WorkspaceLicence;
