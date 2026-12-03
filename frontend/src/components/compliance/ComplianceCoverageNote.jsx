import { complianceCoverageSentence } from "../../utils/securityCoverage";

const ComplianceCoverageNote = ({ summary, recentScans }) => {
	const text = complianceCoverageSentence(summary, recentScans);
	if (!text) return null;
	return (
		<p
			data-testid="coverage-note"
			className="text-sm text-secondary-600 dark:text-white/80"
		>
			{text}
		</p>
	);
};

export default ComplianceCoverageNote;
