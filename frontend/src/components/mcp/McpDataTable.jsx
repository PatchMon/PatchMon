import TableShell from "../ui/TableShell";

const TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white";

const cell = (column, row) =>
	column.render ? column.render(row) : (row[column.key] ?? "-");

const McpDataTable = ({ columns, rows, rowKey, label }) => {
	const [primary, ...rest] = columns;
	const keyed = rows.map((row, index) => ({ row, key: rowKey(row, index) }));

	return (
		<div className="flex flex-col gap-3">
			<ul className="md:hidden flex flex-col gap-3" aria-label={label}>
				{keyed.map(({ row, key }) => (
					<li
						key={key}
						className="border border-secondary-200 dark:border-secondary-600 rounded-lg p-3 flex flex-col gap-2"
					>
						<div className="text-sm font-medium text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
							{cell(primary, row)}
						</div>
						<dl className="grid grid-cols-2 gap-2 text-sm">
							{rest.map((column) => (
								<div
									key={column.key}
									className={column.wide ? "col-span-2" : undefined}
								>
									<dt className="text-secondary-500 dark:text-secondary-400">
										{column.label}
									</dt>
									<dd className="text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
										{cell(column, row)}
									</dd>
								</div>
							))}
						</dl>
					</li>
				))}
			</ul>
			<TableShell className="hidden md:block">
				<table
					className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600"
					aria-label={label}
				>
					<thead className="bg-secondary-50 dark:bg-secondary-700">
						<tr>
							{columns.map((column) => (
								<th key={column.key} scope="col" className={TH}>
									{column.label}
								</th>
							))}
						</tr>
					</thead>
					<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
						{keyed.map(({ row, key }) => (
							<tr
								key={key}
								className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
							>
								{columns.map((column) => (
									<td
										key={column.key}
										className={`${TD} ${column.nowrap ? "whitespace-nowrap" : "[overflow-wrap:anywhere]"}`}
									>
										{cell(column, row)}
									</td>
								))}
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
		</div>
	);
};

export default McpDataTable;
