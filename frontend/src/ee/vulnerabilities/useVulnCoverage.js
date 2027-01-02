import { useQuery } from "@tanstack/react-query";
import { vulnSummaryQuery } from "../../queries/pageQueries";
import {
	vulnCoverage,
	vulnCoverageSentence,
} from "../../utils/securityCoverage";

export const useVulnCoverage = (options) => {
	const { data } = useQuery(vulnSummaryQuery);
	if (!data) return null;
	return vulnCoverageSentence(data.totals, data.last_scan_at, options);
};

export const useCountsIncomplete = () =>
	Boolean(useQuery(vulnSummaryQuery).data?.counts_incomplete);

export const useNothingChecked = () => {
	const { data } = useQuery(vulnSummaryQuery);
	const { scanned, notChecked } = vulnCoverage(data?.totals);
	return scanned === 0 && notChecked > 0;
};
