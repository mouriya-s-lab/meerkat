import { batch, signal } from "nsh";
import type { Page } from "../i18n/common";

export type ProgramId = "council" | "guardians";

export type OpenSession = { program: ProgramId; id: string };

export type IssueView = "list" | "graph";

export const page = signal<Page>("overview");
export const paletteOpen = signal(false);

export const selectedIssue = signal<string | null>(null);
export const openedAgenda = signal<string | null>(null);
export const issueView = signal<IssueView>("list");
export const selectedImplementation = signal<string | null>(null);
export const openSession = signal<OpenSession | null>(null);

export function issueKey(repo: string, number: number): string {
  return `${repo}#${number}`;
}

export function go(next: Page): void {
  batch(() => {
    paletteOpen.set(false);
    page.set(next);
  });
}

export function openDetail(issue: string): void {
  batch(() => {
    paletteOpen.set(false);
    selectedIssue.set(issue);
    openedAgenda.set(issue);
    page.set("issues");
  });
}

export function showIssues(view: IssueView): void {
  batch(() => {
    paletteOpen.set(false);
    openedAgenda.set(null);
    issueView.set(view);
    page.set("issues");
  });
}

export function openImplementation(issue: string): void {
  batch(() => {
    paletteOpen.set(false);
    selectedImplementation.set(issue);
    page.set("implementations");
  });
}

export function showSession(session: OpenSession): void {
  batch(() => {
    paletteOpen.set(false);
    openSession.set(session);
    page.set("sessions");
  });
}

export type SessionFilter = { program: ProgramId | null; kind: string | null; state: "running" | "done" | "failed" | null };
export const sessionFilter = signal<SessionFilter>({ program: null, kind: null, state: null });

export function focusFailed(program: ProgramId, kind: string): void {
  batch(() => {
    paletteOpen.set(false);
    sessionFilter.set({ program, kind, state: "failed" });
    openSession.set(null);
    page.set("sessions");
  });
}
