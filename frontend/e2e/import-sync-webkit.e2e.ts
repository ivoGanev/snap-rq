import { test } from '@playwright/test';
import { importSyncTests } from './support/import-sync';

// macOS shows the app in WebKit; switching browsers is only allowed at a file's top level.
test.use({ browserName: 'webkit' });

importSyncTests();
