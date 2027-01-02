import { useQuery } from "@tanstack/react-query";
import { licenseStatusQuery } from "../../../queries/pageQueries";
import { PRIVACY_POLICY_URL } from "../fleet/legalDocuments";
import { EnterpriseLicence, SENT_TO_PATCHMON } from "../fleet/ProvidedTerms";

// Agreed wording for clients. Do not change it without a review.
const pointsToPassOn = (msp) => {
	const name = msp || "your provider";
	return [
		...SENT_TO_PATCHMON,
		`${msp || "Your provider"} runs this server and its database, so it can see and change everything in your workspace. Your agreement on data protection is with ${name}.`,
		`If ${name} suspends the workspace, you cannot sign in and your hosts are no longer patched from it. If ${name} deletes it, your data is gone. Ask for a copy first.`,
		`If ${name}'s licence ends, PRO features stop for your workspace too.`,
		`Your contract for this licence is with ${name}. Ask them for support.`,
	];
};

const ClientTerms = () => {
	const { data: status } = useQuery(licenseStatusQuery);
	const points = pointsToPassOn(status?.licence?.customer?.trim());
	return (
		<div className="flex flex-col gap-2 text-sm text-secondary-700 [overflow-wrap:anywhere] dark:text-secondary-200">
			<p>
				Your client does not see the terms for the paid features, so please tell
				your client about them.
			</p>
			<ul className="list-disc space-y-1 pl-5">
				{points.map((point) => (
					<li key={point}>{point}</li>
				))}
			</ul>
			<p>
				To read and pass on: <EnterpriseLicence />,{" "}
				<a
					href={PRIVACY_POLICY_URL}
					target="_blank"
					rel="noopener noreferrer"
					className="font-medium text-primary-600 underline dark:text-primary-400"
				>
					Privacy Policy
				</a>
			</p>
		</div>
	);
};

export default ClientTerms;
