export const changeNoun = (count: number) => (count === 1 ? "change" : "changes");

export const countOf = (count: number, noun: string, plural = `${noun}s`) => `${count.toLocaleString()} ${count === 1 ? noun : plural}`;
