const Headline = ({ name, lines }) => (
	<div className="min-w-0 break-words">
		<p className="text-xl font-semibold text-secondary-900 dark:text-white">
			{name}
		</p>
		{lines.filter(Boolean).map((line) => (
			<p
				key={line}
				className="mt-1 text-sm text-secondary-700 dark:text-secondary-200"
			>
				{line}
			</p>
		))}
	</div>
);

export default Headline;
