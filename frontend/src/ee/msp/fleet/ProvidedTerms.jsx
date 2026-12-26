const PRIVACY_POLICY_URL = "https://patchmon.net/legal/privacy-policy";

const ProvidedTerms = ({ name }) => (
	<section
		aria-label="The licence you get"
		className="flex flex-col gap-2 text-sm text-secondary-700 [overflow-wrap:anywhere] dark:text-secondary-200"
	>
		<p className="font-medium text-secondary-900 dark:text-white">
			{name} provides a PRO licence for this server.
		</p>
		<ul className="list-disc space-y-1 pl-5">
			<li>
				About once a day, this server tells PatchMon (9 Technology Group Ltd)
				its installation ID, version, number of hosts and number of active
				users. PatchMon also sees its IP address. No host names or user names
				are sent.
			</li>
			<li>If CVE scanning is on, package names and versions are sent too.</li>
			<li>
				{name} sees this server's address, version, licence state, and how many
				hosts and updates it has.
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
			By joining you accept the PatchMon Enterprise Licence for the PRO
			features. See also the{" "}
			<a
				href={PRIVACY_POLICY_URL}
				target="_blank"
				rel="noopener noreferrer"
				className="font-medium text-primary-600 underline dark:text-primary-400"
			>
				Privacy Policy
			</a>
			.
		</p>
	</section>
);

export default ProvidedTerms;
