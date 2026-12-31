const RunApiCredential = ({ run, className = "" }) =>
	run.api_credential_name ? (
		<span
			className={`block text-xs text-secondary-600 dark:text-secondary-300 whitespace-normal [overflow-wrap:anywhere] ${className}`}
		>
			Started by API credential {run.api_credential_name}
		</span>
	) : null;

export default RunApiCredential;
