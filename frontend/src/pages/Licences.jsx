import { useQuery } from "@tanstack/react-query";
import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { LicencePageError } from "../components/licence/LicencePageState";
import LoadingBlock from "../components/ui/LoadingBlock";
import SegmentedControl from "../components/ui/SegmentedControl";
import { versionAPI } from "../utils/api";
import { LICENCE_TEXTS } from "../utils/licenceTexts";

const REPOSITORY = "https://github.com/PatchMon/PatchMon";
const SUPPORT = "support@patchmon.net";

const linkClass =
	"inline-flex min-h-[44px] items-center gap-1.5 text-sm font-medium text-primary-600 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 rounded md:min-h-0 dark:text-primary-400";

const loadText = async (url, signal) => {
	const res = await fetch(url, { signal });
	// The server answers an unknown path with the app's own page and status 200.
	if (!res.ok || res.headers.get("content-type")?.includes("html"))
		throw new Error(`No licence text at ${url}`);
	return res.text();
};

const SourceCode = () => {
	const { data } = useQuery({
		queryKey: ["versionInfo"],
		queryFn: () => versionAPI.getCurrent().then((res) => res.data),
		staleTime: 300000,
	});
	const release = /^\d+\.\d+\.\d+$/.test(data?.version) ? data.version : null;

	return (
		<div className="card p-4 sm:p-6">
			<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
				Source code
			</h2>
			<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
				The source code of PatchMon{release && ` ${release}`} is on GitHub, free
				of charge. PatchMon is open source under the AGPLv3, with Enterprise
				features under the PatchMon Enterprise Licence.
			</p>
			<a
				href={release ? `${REPOSITORY}/tree/v${release}` : REPOSITORY}
				target="_blank"
				rel="noopener noreferrer"
				className={`${linkClass} mt-2`}
			>
				{REPOSITORY.replace("https://", "")}
				<ExternalLink className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
				<span className="sr-only">(opens in a new tab)</span>
			</a>
			<p className="mt-2 text-sm text-secondary-600 dark:text-secondary-300">
				Can't find the source of this version there? Write to{" "}
				<a
					href={`mailto:${SUPPORT}`}
					className="font-medium text-primary-600 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 rounded dark:text-primary-400"
				>
					{SUPPORT}
				</a>{" "}
				and we'll send you a download link, free of charge.
			</p>
		</div>
	);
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
			<SourceCode />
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
							message="Reload the page. If that does not help, check your connection to the server."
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
