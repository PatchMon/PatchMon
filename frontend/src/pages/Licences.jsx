import { Code, ExternalLink, FileText } from "lucide-react";
import { LICENCE_TEXTS } from "../utils/licenceTexts";

const ROWS = [
	...LICENCE_TEXTS.map(({ label, file, url }) => ({
		label,
		detail: file,
		url,
		icon: FileText,
	})),
	{
		label: "Source code",
		detail: "github.com/PatchMon/PatchMon",
		url: "https://github.com/PatchMon/PatchMon",
		icon: Code,
	},
];

const Licences = () => (
	<div className="card p-4 sm:p-6">
		<ul className="grid gap-3">
			{ROWS.map(({ label, detail, url, icon: Icon }) => (
				<li key={label}>
					<a
						href={url}
						target="_blank"
						rel="noopener noreferrer"
						className="flex min-h-[44px] items-center gap-3 rounded-lg border border-secondary-200 p-3 transition-colors hover:bg-secondary-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-secondary-600 dark:hover:bg-secondary-700"
					>
						<Icon
							className="h-5 w-5 flex-shrink-0 text-primary-600 dark:text-primary-400"
							aria-hidden="true"
						/>
						<span className="min-w-0 flex-1">
							<span className="block text-sm font-medium text-secondary-900 dark:text-white">
								{label}
							</span>
							<span className="block break-words text-sm text-secondary-600 dark:text-secondary-300">
								{detail}
							</span>
						</span>
						<ExternalLink
							className="h-4 w-4 flex-shrink-0 text-secondary-400"
							aria-hidden="true"
						/>
						<span className="sr-only">(opens in a new tab)</span>
					</a>
				</li>
			))}
		</ul>
	</div>
);

export default Licences;
