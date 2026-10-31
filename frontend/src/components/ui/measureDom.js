export const measureInElement = (el, text, { fontSize, fontWeight } = {}) => {
	if (!el) return 0;
	const probe = document.createElement("span");
	probe.setAttribute("aria-hidden", "true");
	probe.style.cssText =
		"position:absolute;visibility:hidden;white-space:nowrap;left:0;top:0;pointer-events:none";
	if (fontSize) probe.style.fontSize = fontSize;
	if (fontWeight) probe.style.fontWeight = fontWeight;
	probe.textContent = String(text ?? "");
	el.appendChild(probe);
	const width = probe.getBoundingClientRect().width;
	probe.remove();
	return width;
};
