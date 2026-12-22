const Panel = ({ title, text, children }) => (
	<section className="card p-4 sm:p-6 flex flex-col gap-4">
		<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
			{title}
		</h2>
		{text && (
			<p className="break-words text-sm text-secondary-700 dark:text-secondary-200">
				{text}
			</p>
		)}
		{children}
	</section>
);

export default Panel;
