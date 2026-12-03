import { useQuery } from "@tanstack/react-query";
import { vulnSummaryQuery } from "../../queries/pageQueries";
import { vulnCoverageSentence } from "../../utils/securityCoverage";

export const useVulnCoverage = (options) => {
	const { data } = useQuery(vulnSummaryQuery);
	if (!data) return null;
	return vulnCoverageSentence(data.totals, data.last_scan_at, options);
};
