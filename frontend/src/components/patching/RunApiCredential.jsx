const RunApiCredential = ({
	run,
	className = "",
	colour = "text-secondary-600 dark:text-secondary-300",
}) =>
	run.api_credential_name ? (
		<span
			className={`block text-xs whitespace-normal [overflow-wrap:anywhere] ${colour} ${className}`}
		>
			Started by API credential {run.api_credential_name}
		</span>
	) : null;

export default RunApiCredential;
