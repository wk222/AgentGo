// The approval phrase table now lives in the desktop app's shared layer so both products say the same words before a
// person approves a call. Kept as a re-export because the tests and transcript.ts import it from here.
export { approvalPhrase } from '@agentgo/shared/approvalPhrase'
