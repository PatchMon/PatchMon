import { PRIVACY_POLICY_URL } from "../fleet/legalDocuments";
import { EnterpriseLicence, SENT_TO_PATCHMON } from "../fleet/ProvidedTerms";

const POINTS = [
	...SENT_TO_PATCHMON,
	"Their contract for this licence is with you. They ask you for support.",
];

const ClientTerms = () => (
	<div className="flex flex-col gap-2 text-sm text-secondary-700 dark:text-secondary-200">
		<p>
			Your client does not see the terms for the paid features, so please tell
			your client about them.
		</p>
		<ul className="list-disc space-y-1 pl-5">
			{POINTS.map((point) => (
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

export default ClientTerms;
