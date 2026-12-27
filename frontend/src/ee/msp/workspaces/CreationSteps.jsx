import { Check, Circle, RefreshCw, X } from "lucide-react";
import { STEP_LABELS } from "./workspaceText";

const MARKS = {
	done: { icon: Check, tone: "text-success-600 dark:text-success-400" },
	running: {
		icon: RefreshCw,
		tone: "animate-spin text-primary-600 motion-reduce:animate-none dark:text-primary-400",
	},
	stopped: { icon: X, tone: "text-danger-600 dark:text-danger-400" },
	later: { icon: Circle, tone: "text-secondary-400" },
};

const WORDS = {
	done: "done",
	running: "in progress",
	stopped: "stopped here",
	later: "not started",
};

const CreationSteps = ({ creation }) => {
	const next = creation.steps.find((step) => !creation.done.includes(step));
	const markOf = (step) => {
		if (creation.done.includes(step)) return "done";
		if (step !== next) return "later";
		return creation.running ? "running" : "stopped";
	};
	return (
		<ol className="flex flex-col gap-2" aria-label="Creation steps">
			{creation.steps.map((step) => {
				const mark = markOf(step);
				const { icon: Icon, tone } = MARKS[mark];
				return (
					<li
						key={step}
						aria-current={step === next ? "step" : undefined}
						className={`flex items-center gap-3 text-sm ${
							mark === "later"
								? "text-secondary-500 dark:text-secondary-400"
								: "text-secondary-900 dark:text-white"
						}`}
					>
						<Icon
							className={`h-4 w-4 flex-shrink-0 ${tone}`}
							aria-hidden="true"
						/>
						{STEP_LABELS[step] ?? step}
						<span className="sr-only">, {WORDS[mark]}</span>
					</li>
				);
			})}
		</ol>
	);
};

export default CreationSteps;
