import { startWorld } from "./world";

export default async function globalSetup(): Promise<void> {
  await startWorld();
}
