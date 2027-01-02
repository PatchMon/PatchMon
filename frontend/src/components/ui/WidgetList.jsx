const WidgetList = ({ rows }) => (
	<div className="relative flex-1 min-h-[10rem]">
		<ul className="absolute inset-0 overflow-y-auto rounded-lg border border-secondary-200 dark:border-secondary-700 divide-y divide-secondary-200 dark:divide-secondary-700 text-sm">
			{rows.map(({ key, primary, meta, onClick }) => {
				const content = (
					<>
						<span className="min-w-0 flex-1 basis-32 break-words">
							{primary}
						</span>
						{meta && (
							<span className="flex flex-wrap items-center gap-2 text-xs text-secondary-500 dark:text-white">
								{meta}
							</span>
						)}
					</>
				);
				const rowClass =
					"flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-3 py-1.5 text-left max-md:min-h-[44px]";
				return (
					<li
						key={key}
						className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50 transition-colors"
					>
						{onClick ? (
							<button type="button" onClick={onClick} className={rowClass}>
								{content}
							</button>
						) : (
							<div className={rowClass}>{content}</div>
						)}
					</li>
				);
			})}
		</ul>
	</div>
);

export default WidgetList;
