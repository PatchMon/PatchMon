import { useId, useState } from "react";
import { MAX_PACKAGES } from "./clientPatch";

const ClientPackagePicker = ({ rows, chosen, onChange }) => {
	const legendId = useId();
	const [search, setSearch] = useState("");
	const term = search.trim().toLowerCase();
	const shown = rows.filter((row) =>
		row.packages.name.toLowerCase().includes(term),
	);
	const toggle = (name) => {
		const next = new Set(chosen);
		if (!next.delete(name)) next.add(name);
		onChange(next);
	};

	return (
		<div className="flex flex-col gap-2">
			<p
				id={legendId}
				className="text-sm font-medium text-secondary-900 dark:text-white"
			>
				Packages ({chosen.size} chosen)
			</p>
			<input
				type="search"
				value={search}
				onChange={(e) => setSearch(e.target.value)}
				onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
				placeholder="Search packages"
				aria-label="Search packages"
				className="input w-full min-h-[44px] md:min-h-0"
			/>
			<ul
				aria-labelledby={legendId}
				className="max-h-60 divide-y divide-secondary-200 overflow-auto rounded-md border border-secondary-200 dark:divide-secondary-600 dark:border-secondary-600"
			>
				{shown.map((row) => (
					<li key={row.id}>
						<label className="flex min-h-[44px] cursor-pointer items-center gap-3 px-3 py-2 text-sm">
							<input
								type="checkbox"
								checked={chosen.has(row.packages.name)}
								disabled={
									chosen.size >= MAX_PACKAGES && !chosen.has(row.packages.name)
								}
								onChange={() => toggle(row.packages.name)}
								className="h-4 w-4 flex-shrink-0 accent-primary-600"
							/>
							<span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
								<span className="block text-secondary-900 dark:text-white">
									{row.packages.name}
								</span>
								<span className="block font-mono text-xs text-secondary-600 dark:text-secondary-300">
									{row.current_version}
									{row.available_version && ` to ${row.available_version}`}
								</span>
							</span>
							{row.is_security_update && (
								<span className="badge-danger flex-shrink-0">Security</span>
							)}
						</label>
					</li>
				))}
				{shown.length === 0 && (
					<li className="px-3 py-4 text-center text-sm text-secondary-600 dark:text-secondary-300">
						No packages match your search
					</li>
				)}
			</ul>
			{chosen.size >= MAX_PACKAGES && (
				<p className="text-xs text-secondary-600 dark:text-secondary-300">
					{MAX_PACKAGES} packages is the most for one patch.
				</p>
			)}
		</div>
	);
};

export default ClientPackagePicker;
