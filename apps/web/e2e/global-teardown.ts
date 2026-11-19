import { stopWorld } from "./world";

export default function globalTeardown(): void {
  stopWorld();
}
