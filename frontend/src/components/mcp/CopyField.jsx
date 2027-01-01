import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { copyText } from "../../utils/clipboard";

const CopyField = ({ value, label }) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const timer = useRef(null);

	useEffect(() => () => window.clearTimeout(timer.current), []);

	const handleCopy = async () => {
		if (await copyText(value)) {
			setCopied(true);
			window.clearTimeout(timer.current);
			timer.current = window.setTimeout(() => setCopied(false), 2000);
		} else {
			toast.error("Could not copy. Select the text and copy it manually.");
		}
	};

	return (
		<div className="flex flex-col sm:flex-row gap-2">
			<code className="flex-1 min-w-0 px-3 py-2 rounded-md bg-secondary-50 dark:bg-secondary-900 border border-secondary-200 dark:border-secondary-600 text-sm font-mono text-secondary-900 dark:text-white whitespace-pre-wrap [overflow-wrap:anywhere]">
				{value}
			</code>
			<button
				type="button"
				onClick={handleCopy}
				aria-label={`Copy ${label}`}
				className="btn-outline flex items-center justify-center gap-2 min-h-[44px] sm:min-h-0 flex-shrink-0"
			>
				{copied ? (
					<Check className="h-4 w-4 text-success-600 dark:text-success-400" />
				) : (
					<Copy className="h-4 w-4" />
				)}
				{copied ? "Copied" : "Copy"}
			</button>
		</div>
	);
};

export default CopyField;
