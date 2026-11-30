import {defineConfig} from '@playwright/test';
export default defineConfig({testDir:'e2e',timeout:30000,workers:1,use:{browserName:'chromium',launchOptions:process.env.LYNX_TEST_BROWSER?{executablePath:process.env.LYNX_TEST_BROWSER}:undefined}});
