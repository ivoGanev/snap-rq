import { test } from '@playwright/test';
import { groupDetailsTests } from './support/group-details';

// macOS shows the app in WebKit; switching browsers is only allowed at a file's top level.
test.use({ browserName: 'webkit' });

groupDetailsTests();
