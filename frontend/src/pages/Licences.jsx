import { useQuery } from "@tanstack/react-query";
import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { LicencePageError } from "../components/licence/LicencePageState";
import LoadingBlock from "../components/ui/LoadingBlock";
import SegmentedControl from "../components/ui/SegmentedControl";
import { LICENCE_TEXTS, SOURCE_URL } from "../utils/licenceTexts";

const linkClass =
	"inline-flex min-h-[44px] items-center gap-1.5 text-sm font-medium text-primary-600 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 rounded md:min-h-0 dark:text-primary-400";

const loadText = async (url, signal) => {
	const res = await fetch(url, { signal });
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	return res.text();
};

const Licences = () => {
	const [file, setFile] = useState(LICENCE_TEXTS[0].file);
	const { url } = LICENCE_TEXTS.find((text) => text.file === file);
	const { data, isError, refetch } = useQuery({
		queryKey: ["licenceText", url],
		queryFn: ({ signal }) => loadText(url, signal),
		staleTime: Number.POSITIVE_INFINITY,
	});

	return (
		<div className="space-y-6">
			<div className="card p-4 sm:p-6">
				<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
					Source code
				</h2>
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					The source code of PatchMon is public.
				</p>
				<a
					href={SOURCE_URL}
					target="_blank"
					rel="noopener noreferrer"
					className={`${linkClass} mt-2`}
				>
					{SOURCE_URL.replace("https://", "")}
					<ExternalLink className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
					<span className="sr-only">(opens in a new tab)</span>
				</a>
			</div>
			<div className="card p-4 sm:p-6">
				<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
					Licences
				</h2>
				<div className="mt-3 flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
					<SegmentedControl
						value={file}
						options={LICENCE_TEXTS.map((text) => ({
							value: text.file,
							label: text.label,
						}))}
						onChange={setFile}
						ariaLabel="Licence text"
					/>
					<a
						href={url}
						target="_blank"
						rel="noopener noreferrer"
						className={linkClass}
					>
						Open as a text file
						<ExternalLink
							className="h-4 w-4 flex-shrink-0"
							aria-hidden="true"
						/>
						<span className="sr-only">(opens in a new tab)</span>
					</a>
				</div>
				<div className="mt-4">
					{isError ? (
						<LicencePageError
							title="The text could not be loaded"
							message="Check your connection to the server."
							onRetry={() => refetch()}
						/>
					) : data === undefined ? (
						<LoadingBlock />
					) : (
						<pre className="whitespace-pre-wrap break-words font-mono text-xs text-secondary-800 dark:text-secondary-100">
							{data}
						</pre>
					)}
				</div>
			</div>
		</div>
	);
};

export default Licences;
