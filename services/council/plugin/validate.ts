export interface DeliverCheck {
	repos: string[];
}

const sameRef = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

export function emptyDeliverFields(repo: string, title: string, body: string): string[] {
	const empties: string[] = [];
	if (repo.trim() === "") empties.push("repo");
	if (title.trim() === "") empties.push("title");
	if (body.trim() === "") empties.push("body");
	return empties;
}

export function checkDeliver(check: DeliverCheck, id: string, deliver: { repo: string; title: string; body: string } | null | undefined): string | null {
	if (deliver === null || deliver === undefined) return null;
	const empties = emptyDeliverFields(deliver.repo, deliver.title, deliver.body);
	if (empties.length > 0) {
		return `rows (${id}): deliver.${empties.join(", deliver.")} is empty`;
	}
	if (!check.repos.some(c => sameRef(c, deliver.repo))) {
		return `rows (${id}): deliver.repo ${deliver.repo} is not a code repository: [${check.repos.join(", ")}]`;
	}
	return null;
}

export const isCodeRepo = (check: DeliverCheck, repo: string): boolean => check.repos.some(c => sameRef(c, repo));
