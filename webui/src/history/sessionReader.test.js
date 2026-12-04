import { describe, expect, it, vi } from 'vitest';
import { createSessionReader } from './sessionReader.js';

const charge = { kind: 'charge', ts: 200, charge: { start_ts: 100 } };
const chargeDoc = { charge: { start_ts: 100, end_ts: 200 }, samples: [] };

function deferred() {
  let resolve;
  const request = new Promise((complete) => {
    resolve = complete;
  });
  return { request, resolve };
}

describe('session detail reader', () => {
  it('dedupes pending reads and reuses a validated document, even with no samples', async () => {
    const reply = deferred();
    const read = vi.fn(() => reply.request);
    const readSession = createSessionReader(read);
    const preview = readSession(charge);
    const dialog = readSession({ ...charge });
    reply.resolve({ doc: chargeDoc });

    expect((await preview).doc).toBe(chargeDoc);
    expect((await dialog).doc).toBe(chargeDoc);
    expect((await readSession(charge)).doc).toBe(chargeDoc);
    expect(read).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('session 200 charge'), {
      samples: 'array',
    });
  });

  it('validates the start time for each reader of a same-second charge', async () => {
    const read = vi.fn().mockResolvedValue({ doc: chargeDoc });
    const readSession = createSessionReader(read);
    const other = { ...charge, charge: { start_ts: 150 } };
    const [match, mismatch] = await Promise.all([readSession(charge), readSession(other)]);

    expect(read).toHaveBeenCalledTimes(1);
    expect(match.doc).toBe(chargeDoc);
    expect(mismatch).toMatchObject({ doc: null, err: { key: 'sd_error' } });
    expect((await readSession(other)).doc).toBeNull();
    expect((await readSession({ kind: 'charge', ts: 200 })).doc).toBe(chargeDoc);
  });

  it('validates discharge identity and separates discharge from charge at the same timestamp', async () => {
    const discharge = { ts: 200, secs: 60, start_cap: 90 };
    const dischargeDoc = { discharge, samples: [] };
    const read = vi
      .fn()
      .mockResolvedValueOnce({ doc: chargeDoc })
      .mockResolvedValue({ doc: dischargeDoc });
    const readSession = createSessionReader(read);
    const event = { kind: 'discharge', ts: 200, discharge };
    expect((await readSession(charge)).doc).toBe(chargeDoc);
    expect((await readSession(event)).doc).toBe(dischargeDoc);
    expect((await readSession({ ...event, discharge: { ...discharge, secs: 30 } })).doc).toBeNull();
  });

  it('releases failures and rejects invalid commands without executing them', async () => {
    const read = vi
      .fn()
      .mockRejectedValueOnce(new Error('read failed'))
      .mockResolvedValueOnce({ error: { key: 'err_struct' } })
      .mockResolvedValue({ doc: chargeDoc });
    const readSession = createSessionReader(read);
    const failed = await Promise.all([readSession(charge), readSession(charge)]);

    expect(failed.map((result) => result.err.key)).toEqual(['sd_error', 'sd_error']);
    expect((await readSession({ ...charge, ts: '200' })).err.key).toBe('sd_error');
    expect((await readSession(charge)).err.key).toBe('err_struct');
    expect((await readSession(charge)).doc).toBe(chargeDoc);
    expect(read).toHaveBeenCalledTimes(3);
  });
});
