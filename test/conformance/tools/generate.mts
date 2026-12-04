#!/usr/bin/env tsx

import { main } from "./generate-fixtures.mts";

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
