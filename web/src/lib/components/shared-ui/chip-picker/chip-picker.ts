// Rules of the chip picker (ChipPicker.svelte): an ordered list of chosen values shown as
// removable chips, plus a pull-down of the values not chosen yet.

export type ChipValue = string | number;

export type ChipOption = {
	value: ChipValue;
	label: string;
	/** Shown next to the label in the pull-down, for example a key or a subject. */
	hint?: string;
};

/** The options not chosen yet, in their listed order. */
export function availableOptions(options: ChipOption[], chosen: ChipValue[]): ChipOption[] {
	const have = new Set(chosen);
	return options.filter((option) => !have.has(option.value));
}

/** Adds a value at the end; a value already chosen is not added twice. */
export function addChip(chosen: ChipValue[], value: ChipValue): ChipValue[] {
	return chosen.includes(value) ? chosen : [...chosen, value];
}

/** Removes a value, unless that would leave fewer than minItems chosen. */
export function removeChip(chosen: ChipValue[], value: ChipValue, minItems = 0): ChipValue[] {
	if (!chosen.includes(value) || chosen.length <= minItems) return chosen;
	return chosen.filter((item) => item !== value);
}

/** Whether a chosen value may be removed under minItems. */
export function canRemove(chosen: ChipValue[], minItems = 0): boolean {
	return chosen.length > minItems;
}

/** The label of a chosen value; a value with no option shows as itself. */
export function chipLabel(options: ChipOption[], value: ChipValue): string {
	return options.find((option) => option.value === value)?.label ?? String(value);
}
