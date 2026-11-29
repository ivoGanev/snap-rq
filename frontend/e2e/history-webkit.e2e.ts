import { test } from '@playwright/test';
import { historyTests } from './support/history';

// macOS shows the app in WebKit; switching browsers is only allowed at a file's top level.
test.use({ browserName: 'webkit' });

historyTests();
