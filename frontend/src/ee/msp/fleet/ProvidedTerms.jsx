import { useState } from "react";
import LicenceTextDialog from "./LicenceTextDialog";
import { ENTERPRISE_LICENCE, PRIVACY_POLICY_URL } from "./legalDocuments";

const LINK = "font-medium text-primary-600 underline dark:text-primary-400";
const NAME = "PatchMon Enterprise Licence";

export const SENT_TO_PATCHMON = [
	"About once a day, this server tells PatchMon (9 Technology Group Ltd) its installation ID and fingerprint, its version, its number of hosts (in total, active in the last 30 days, by platform and by module), how many hosts are read-only, since when, and when they get a warning and are removed, its number of active users, and which licence keys and formats it accepts. PatchMon also sees and stores its IP address. No host names or user names are sent.",
	"If CVE scanning is on, package names and versions are sent too.",
];

export const EnterpriseLicence = () => {
	const [reading, setReading] = useState(false);
	if (!ENTERPRISE_LICENCE.load) return NAME;
	return (
		<>
			<button type="button" onClick={() => setReading(true)} className={LINK}>
				{NAME}
			</button>
			{reading && <LicenceTextDialog onClose={() => setReading(false)} />}
		</>
	);
};

const ProvidedTerms = ({ name }) => (
	<section
		aria-label="The licence you get"
		className="flex flex-col gap-2 text-sm text-secondary-700 [overflow-wrap:anywhere] dark:text-secondary-200"
	>
		<p className="font-medium text-secondary-900 dark:text-white">
			{name} provides a PRO licence for this server.
		</p>
		<ul className="list-disc space-y-1 pl-5">
			{SENT_TO_PATCHMON.map((point) => (
				<li key={point}>{point}</li>
			))}
			<li>
				{name} sees this server's address, installation ID, version, licence
				state, why a licence could not be installed, and how many hosts and
				updates it has.
			</li>
			<li>
				If you leave the fleet, PRO features stop straight away. If {name} ends
				the licence, they stop within 37 days. PatchMon and your data stay.
			</li>
			<li>
				Your contract for this licence is with {name}. Ask them for support.
			</li>
		</ul>
		<p>
			By joining you accept the <EnterpriseLicence /> for the PRO features. See
			also the{" "}
			<a
				href={PRIVACY_POLICY_URL}
				target="_blank"
				rel="noopener noreferrer"
				className={LINK}
			>
				Privacy Policy
			</a>
			.
		</p>
	</section>
);

export default ProvidedTerms;
