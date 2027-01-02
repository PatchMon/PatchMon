import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import InlineMultiGroupEdit from "../../components/InlineMultiGroupEdit";

const observers = new Set();
let areaWidth = 400;

const observedCount = () => {
	let total = 0;
	for (const observer of observers) total += observer.targets.size;
	return total;
};

beforeAll(() => {
	vi.stubGlobal(
		"ResizeObserver",
		class {
			constructor(callback) {
				this.callback = callback;
				this.targets = new Set();
				observers.add(this);
			}
			observe(el) {
				this.targets.add(el);
			}
			unobserve(el) {
				this.targets.delete(el);
			}
			disconnect() {
				this.targets.clear();
			}
		},
	);
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
		function () {
			const width = this.hasAttribute("data-group-pill")
				? this.textContent.length * 7 + 20
				: 0;
			return { width, height: 0, top: 0, left: 0, right: width, bottom: 0 };
		},
	);
	Object.defineProperty(HTMLElement.prototype, "clientWidth", {
		configurable: true,
		get() {
			return this.hasAttribute("data-group-layout") ? areaWidth : 0;
		},
	});
});

const resize = (width) => {
	areaWidth = width;
	act(() => {
		for (const observer of observers) {
			observer.callback(
				Array.from(observer.targets).map((target) => ({ target })),
			);
		}
	});
};

const options = [
	{ id: "a", name: "Production", color: "#ef4444" },
	{ id: "b", name: "Staging", color: "#22c55e" },
	{ id: "c", name: "Database", color: "#3b82f6" },
	{ id: "d", name: "Edge", color: "#a855f7" },
];

const element = (value, props = {}) => (
	<InlineMultiGroupEdit
		value={value}
		options={options}
		onSave={vi.fn()}
		{...props}
	/>
);

const renderEdit = (value, props) => render(element(value, props));

const layoutOf = (container) =>
	container.querySelector("[data-group-layout]")?.dataset.groupLayout;

beforeEach(() => {
	areaWidth = 400;
});

describe("InlineMultiGroupEdit compactWhenCrowded", () => {
	it("shows Ungrouped for no groups and observes nothing", () => {
		areaWidth = 10;
		renderEdit([], { compactWhenCrowded: true });
		expect(screen.getByText("Ungrouped")).toHaveClass("badge-secondary");
		expect(observedCount()).toBe(0);
	});

	it("keeps a single group as a text pill and observes nothing", () => {
		areaWidth = 10;
		const { container } = renderEdit(["a"], { compactWhenCrowded: true });
		expect(screen.getByText("Production")).toBeInTheDocument();
		expect(screen.queryByRole("img")).toBeNull();
		expect(layoutOf(container)).toBeUndefined();
		expect(observedCount()).toBe(0);
	});

	it("keeps text pills when two groups fit", () => {
		const { container } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("text");
		expect(screen.getByText("Production")).toBeVisible();
		expect(screen.queryByRole("img")).toBeNull();
	});

	it("switches to labelled pills with accessible names when they do not fit", () => {
		areaWidth = 120;
		const { container } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("dots");
		const dot = screen.getByRole("img", { name: "Production" });
		expect(dot).not.toHaveAttribute("title");
		expect(dot).toHaveStyle({ backgroundColor: "#ef4444" });
		expect(dot).toHaveTextContent("PRO");
		expect(screen.getByRole("img", { name: "Staging" })).toHaveTextContent(
			"STA",
		);
		expect(screen.getByRole("img", { name: "Staging" })).toBeInTheDocument();
		expect(screen.queryByText("+1")).toBeNull();
	});

	it("labels multi-word names with initials and disambiguates collisions", () => {
		areaWidth = 120;
		const named = [
			{ id: "a", name: "Prod Web", color: "#ef4444" },
			{ id: "b", name: "Pre Web", color: "#22c55e" },
			{ id: "c", name: "DMZ", color: "#3b82f6" },
		];
		renderEdit(["a", "b", "c"], {
			compactWhenCrowded: true,
			options: named,
		});
		expect(screen.getByRole("img", { name: "Prod Web" })).toHaveTextContent(
			"PW",
		);
		expect(screen.getByRole("img", { name: "Pre Web" })).toHaveTextContent(
			"PRE",
		);
		expect(screen.getByRole("img", { name: "DMZ" })).toHaveTextContent("DMZ");
	});

	it("picks black or white label text for contrast", () => {
		areaWidth = 90;
		const named = [
			{ id: "a", name: "Dark", color: "#1e3a8a" },
			{ id: "b", name: "Light", color: "#facc15" },
		];
		renderEdit(["a", "b"], { compactWhenCrowded: true, options: named });
		expect(screen.getByRole("img", { name: "Dark" })).toHaveStyle({
			color: "#ffffff",
		});
		expect(screen.getByRole("img", { name: "Light" })).toHaveStyle({
			color: "#0f172a",
		});
	});

	it("shows a +N chip listing the hidden group names", () => {
		areaWidth = 70;
		const { container } = renderEdit(["a", "b", "c", "d"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("dots");
		expect(screen.getByRole("img", { name: "Production" })).toBeInTheDocument();
		const chip = screen.getByText("+3");
		expect(chip).not.toHaveAttribute("title");
		expect(chip).toHaveAccessibleName("3 more: Staging, Database, Edge");
	});

	it("re-evaluates when the observed width changes", () => {
		const { container } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("text");
		resize(100);
		expect(layoutOf(container)).toBe("dots");
		resize(400);
		expect(layoutOf(container)).toBe("text");
	});

	it("re-measures when group names change", () => {
		areaWidth = 200;
		const { container, rerender } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("text");
		const longer = options.map((o) =>
			o.id === "a" ? { ...o, name: "Production environment east" } : o,
		);
		rerender(
			element(["a", "b"], { compactWhenCrowded: true, options: longer }),
		);
		expect(layoutOf(container)).toBe("dots");
	});

	it("unobserves on unmount", () => {
		const { unmount } = renderEdit(["a", "b"], { compactWhenCrowded: true });
		expect(observedCount()).toBe(1);
		unmount();
		expect(observedCount()).toBe(0);
	});

	it("serves two cells from the one observer", () => {
		render(
			<>
				{element(["a", "b"], { compactWhenCrowded: true })}
				{element(["c", "d"], { compactWhenCrowded: true })}
			</>,
		);
		expect(observers.size).toBe(1);
		expect(observedCount()).toBe(2);
		resize(100);
		expect(
			document.querySelectorAll('[data-group-layout="dots"]'),
		).toHaveLength(2);
	});

	it("leaves edit mode unaffected and re-measures on return", () => {
		areaWidth = 100;
		const { container } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("dots");
		fireEvent.click(screen.getByTitle("Edit groups"));
		expect(screen.getByText("2 groups selected")).toBeInTheDocument();
		expect(observedCount()).toBe(0);
		fireEvent.click(screen.getByTitle("Cancel"));
		expect(layoutOf(container)).toBe("dots");
		expect(observedCount()).toBe(1);
	});

	it("reveals the edit button on keyboard focus", () => {
		renderEdit(["a", "b"], { compactWhenCrowded: true });
		expect(screen.getByTitle("Edit groups").className).toContain(
			"focus-visible:opacity-100",
		);
	});

	it("without the prop always renders text pills and never observes", () => {
		areaWidth = 10;
		const { container } = renderEdit(["a", "b"]);
		expect(container.querySelector("[data-group-layout]")).toBeNull();
		expect(screen.getByText("Production")).toBeInTheDocument();
		expect(screen.getByText("Staging")).toBeInTheDocument();
		expect(screen.queryByRole("img")).toBeNull();
		expect(observedCount()).toBe(0);
	});
});

describe("InlineMultiGroupEdit without ResizeObserver", () => {
	it("still renders and measures once on mount", () => {
		vi.stubGlobal("ResizeObserver", undefined);
		areaWidth = 100;
		const { container } = renderEdit(["a", "b"], {
			compactWhenCrowded: true,
		});
		expect(layoutOf(container)).toBe("dots");
		vi.unstubAllGlobals();
	});
});

describe("InlineMultiGroupEdit dropdown placement", () => {
	it("opens a long list directly above a trigger low in the window", async () => {
		const many = Array.from({ length: 20 }, (_, i) => ({
			id: `g${i}`,
			name: `Group ${i}`,
			color: "#3b82f6",
		}));
		const innerHeight = window.innerHeight;
		window.innerHeight = 800;
		const rectSpy = vi.mocked(HTMLElement.prototype.getBoundingClientRect);
		const fallback = rectSpy.getMockImplementation();
		rectSpy.mockImplementation(function () {
			if (this.tagName === "BUTTON" && this.textContent.includes("Group 0")) {
				return {
					width: 220,
					height: 30,
					top: 600,
					bottom: 630,
					left: 300,
					right: 520,
				};
			}
			return fallback.call(this);
		});
		try {
			renderEdit(["g0"], { options: many });
			fireEvent.click(screen.getByTitle("Edit groups"));
			const list = await screen.findByText("Group 19");
			const dropdown = list.closest("[data-row-ignore]");
			expect(dropdown.style.top).toBe("356px");
			expect(dropdown.style.maxHeight).toBe("240px");
		} finally {
			rectSpy.mockImplementation(fallback);
			window.innerHeight = innerHeight;
		}
	});
});
