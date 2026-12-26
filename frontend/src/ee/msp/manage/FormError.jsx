const FormError = ({ children }) =>
	children ? (
		<p
			role="alert"
			className="rounded-md border border-danger-200 bg-danger-50 p-3 text-sm text-danger-700 dark:border-danger-700 dark:bg-danger-900/30 dark:text-danger-300"
		>
			{children}
		</p>
	) : null;

export default FormError;
