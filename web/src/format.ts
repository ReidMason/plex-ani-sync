export const changeNoun = (count: number) => (count === 1 ? "change" : "changes");

export const countOf = (count: number, noun: string) => `${count} ${noun}${count === 1 ? "" : "s"}`;
