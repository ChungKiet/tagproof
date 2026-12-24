import type { LiveHit } from './checks.js';

/** The parts of the extension API used here; @types/chrome would be a large dependency for them. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const chrome = (globalThis as any).chrome;

export interface TabState { url: string; host: string; origins: string[]; on: boolean; load: number; hits: LiveHit[] }

const key = (tab: number) => `tab-${tab}`;
/** Session storage: kept in memory, gone when the browser closes, survives the worker being stopped. */
export const read = async (tab: number): Promise<TabState | undefined> => (await chrome.storage.session.get(key(tab)))[key(tab)];
export const keyOf = key;
export const write = (tab: number, s: TabState): Promise<void> => chrome.storage.session.set({ [key(tab)]: s });
export const drop = (tab: number): Promise<void> => chrome.storage.session.remove(key(tab));
