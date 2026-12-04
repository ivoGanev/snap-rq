import { TestBed } from '@angular/core/testing';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AUTO_SAVE_DELAY_MS, AutoSave, CLOSE_SIGNAL } from './auto-save.service';

/** A save that resolves or fails only when the test says so. */
function controlledSave<R = string>() {
  const calls: { changes: Record<string, unknown>; resolve: (r: R) => void; reject: (e: Error) => void }[] = [];
  const save = vi.fn(
    (changes: Record<string, unknown>) =>
      new Promise<R>((resolve, reject) => calls.push({ changes, resolve, reject })),
  );
  return { save, calls };
}

/** A save that lands at once, returning what it saved. */
const instantSave = () => vi.fn(async (changes: Record<string, unknown>) => changes);

describe('AutoSave', () => {
  let autoSave: AutoSave;
  let closing: () => void;
  let saved: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.useFakeTimers();
    saved = vi.fn(async () => undefined);
    TestBed.configureTestingModule({
      providers: [
        {
          provide: CLOSE_SIGNAL,
          useValue: { onClosing: (handler: () => void) => (closing = handler), saved },
        },
      ],
    });
    autoSave = TestBed.inject(AutoSave);
  });

  afterEach(() => {
    vi.useRealTimers();
    TestBed.resetTestingModule();
  });

  describe('saving once typing pauses', () => {
    it('saves nothing before the pause, then once', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS - 1);
      expect(save).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(save).toHaveBeenCalledTimes(1);
      expect(save).toHaveBeenCalledWith({ value: 'a' });
    });

    it('waits again after every change, however long the typing goes on', async () => {
      const save = instantSave();
      for (const value of ['a', 'ab', 'abc', 'abcd', 'abcde']) {
        autoSave.change('variable:1', { value }, save);
        await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS - 100);
      }
      expect(save).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(100);
      expect(save).toHaveBeenCalledTimes(1);
      expect(save).toHaveBeenCalledWith({ value: 'abcde' });
    });

    it('saves changes to different fields of one item together', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { key: 'token' }, save);
      autoSave.change('variable:1', { value: 'abc' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(save).toHaveBeenCalledTimes(1);
      expect(save).toHaveBeenCalledWith({ key: 'token', value: 'abc' });
    });

    it('keeps each item to its own pause', async () => {
      const first = instantSave();
      const second = instantSave();
      autoSave.change('variable:1', { value: 'a' }, first);
      await vi.advanceTimersByTimeAsync(500);
      autoSave.change('variable:2', { value: 'b' }, second);
      await vi.advanceTimersByTimeAsync(500);
      expect(first).toHaveBeenCalledTimes(1);
      expect(second).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(500);
      expect(second).toHaveBeenCalledTimes(1);
    });

    it('saves with the save given last', async () => {
      const older = instantSave();
      const newer = instantSave();
      autoSave.change('variable:1', { value: 'a' }, older);
      autoSave.change('variable:1', { value: 'ab' }, newer);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(older).not.toHaveBeenCalled();
      expect(newer).toHaveBeenCalledWith({ value: 'ab' });
    });
  });

  describe('saving straight away', () => {
    it('flush saves now and nothing follows when the pause would have ended', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      await autoSave.flush('variable:1');
      expect(save).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS * 2);
      expect(save).toHaveBeenCalledTimes(1);
    });

    it('flush with nothing waiting saves nothing', async () => {
      const save = instantSave();
      await expect(autoSave.flush('variable:1')).resolves.toBeUndefined();
      autoSave.change('variable:1', { value: 'a' }, save);
      await autoSave.flush('variable:1');
      await autoSave.flush('variable:1');
      expect(save).toHaveBeenCalledTimes(1);
    });

    it('flushAll saves every item', async () => {
      const first = instantSave();
      const second = instantSave();
      autoSave.change('variable:1', { value: 'a' }, first);
      autoSave.change('script:1', { content: 'b' }, second);
      await autoSave.flushAll();
      expect(first).toHaveBeenCalledWith({ value: 'a' });
      expect(second).toHaveBeenCalledWith({ content: 'b' });
    });

    it('saves everything when a field is left', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      document.dispatchEvent(new FocusEvent('focusout'));
      await vi.advanceTimersByTimeAsync(0);
      expect(save).toHaveBeenCalledTimes(1);
    });

    it('saves everything when the window loses focus', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      window.dispatchEvent(new FocusEvent('blur'));
      await vi.advanceTimersByTimeAsync(0);
      expect(save).toHaveBeenCalledTimes(1);
    });
  });

  describe('closing the app', () => {
    it('tells the backend once every waiting edit has landed', async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      closing();
      await vi.advanceTimersByTimeAsync(0);
      expect(save).toHaveBeenCalledTimes(1);
      expect(saved).not.toHaveBeenCalled();
      calls[0].resolve('ok');
      await vi.advanceTimersByTimeAsync(0);
      expect(saved).toHaveBeenCalledTimes(1);
    });

    it('tells the backend even when a save fails', async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      closing();
      await vi.advanceTimersByTimeAsync(0);
      calls[0].reject(new Error('disk full'));
      await vi.advanceTimersByTimeAsync(0);
      expect(saved).toHaveBeenCalledTimes(1);
    });

    it('tells the backend at once when nothing is waiting', async () => {
      closing();
      await vi.advanceTimersByTimeAsync(0);
      expect(saved).toHaveBeenCalledTimes(1);
    });
  });

  describe('one save at a time', () => {
    it('holds the next save until the one on its way lands, then sends only the newest', async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(calls).toHaveLength(1);

      autoSave.change('variable:1', { value: 'ab' }, save);
      autoSave.change('variable:1', { value: 'abc' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(calls).toHaveLength(1);

      calls[0].resolve('a saved');
      await vi.advanceTimersByTimeAsync(0);
      expect(calls).toHaveLength(2);
      expect(calls[1].changes).toEqual({ value: 'abc' });
    });

    it('sends one more save for several flushes during a save, and all of them wait for it', async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      const first = autoSave.flush('variable:1');
      await vi.advanceTimersByTimeAsync(0);
      autoSave.change('variable:1', { value: 'ab' }, save);
      const landed: number[] = [];
      const second = autoSave.flush('variable:1').then(() => landed.push(2));
      const third = autoSave.flush('variable:1').then(() => landed.push(3));
      await vi.advanceTimersByTimeAsync(0);
      expect(calls).toHaveLength(1);

      calls[0].resolve('a saved');
      await first;
      await vi.advanceTimersByTimeAsync(0);
      expect(calls).toHaveLength(2);
      expect(landed).toEqual([]);

      calls[1].resolve('ab saved');
      await Promise.all([second, third]);
      expect(landed).toEqual([2, 3]);
      expect(calls).toHaveLength(2);
    });

    it('saveNow sends typed changes still waiting along with its own', async () => {
      const save = instantSave();
      autoSave.change('request:1', { url: 'https://example.com/a' }, save);
      const result = await autoSave.saveNow('request:1', { method: 'POST' }, save);
      expect(save).toHaveBeenCalledTimes(1);
      expect(result).toEqual({ url: 'https://example.com/a', method: 'POST' });
    });

    it("saveNow resolves with the save that carried its changes, even an earlier flush's", async () => {
      const { save, calls } = controlledSave();
      autoSave.change('request:1', { url: 'a' }, save);
      void autoSave.flush('request:1');
      await vi.advanceTimersByTimeAsync(0);
      autoSave.change('request:1', { url: 'ab' }, save);
      void autoSave.flush('request:1');
      const now = autoSave.saveNow('request:1', { method: 'POST' }, save);
      await vi.advanceTimersByTimeAsync(0);
      calls[0].resolve('first');
      await vi.advanceTimersByTimeAsync(0);
      expect(calls[1].changes).toEqual({ url: 'ab', method: 'POST' });
      calls[1].resolve('second');
      await expect(now).resolves.toBe('second');
      expect(calls).toHaveLength(2);
    });
  });

  describe('when a save fails', () => {
    it("flush rejects, the save isn't retried, and later edits save as usual", async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      const failed = autoSave.flush('variable:1');
      await vi.advanceTimersByTimeAsync(0);
      calls[0].reject(new Error('gone'));
      await expect(failed).rejects.toThrow('gone');

      await autoSave.flushAll();
      expect(calls).toHaveLength(1);

      autoSave.change('variable:1', { value: 'b' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(calls).toHaveLength(2);
      expect(calls[1].changes).toEqual({ value: 'b' });
    });

    it("flushAll doesn't reject", async () => {
      const { save, calls } = controlledSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      const all = autoSave.flushAll();
      await vi.advanceTimersByTimeAsync(0);
      calls[0].reject(new Error('gone'));
      await expect(all).resolves.toBeUndefined();
    });

    it('a failed save after the pause is logged, not thrown', async () => {
      const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      const save = vi.fn(async () => {
        throw new Error('gone');
      });
      autoSave.change('variable:1', { value: 'a' }, save);
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(error).toHaveBeenCalled();
      error.mockRestore();
    });
  });

  describe('dropping and asking', () => {
    it('cancel drops waiting changes', async () => {
      const save = instantSave();
      autoSave.change('variable:1', { value: 'a' }, save);
      autoSave.cancel('variable:1');
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      await autoSave.flushAll();
      expect(save).not.toHaveBeenCalled();
      expect(autoSave.isUnsaved('variable:1')).toBe(false);
    });

    it('reports changes while waiting, while on their way, and not after they land', async () => {
      const { save, calls } = controlledSave();
      expect(autoSave.isUnsaved('variable:1')).toBe(false);

      autoSave.change('variable:1', { value: 'a' }, save);
      expect(autoSave.pending('variable:1')).toEqual({ value: 'a' });
      expect(autoSave.isUnsaved('variable:1')).toBe(true);

      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      expect(autoSave.pending('variable:1')).toBeNull();
      expect(autoSave.isUnsaved('variable:1')).toBe(true);

      autoSave.change('variable:1', { value: 'ab' }, save);
      expect(autoSave.pending('variable:1')).toEqual({ value: 'ab' });

      calls[0].resolve('a saved');
      await vi.advanceTimersByTimeAsync(AUTO_SAVE_DELAY_MS);
      calls[1].resolve('ab saved');
      await vi.advanceTimersByTimeAsync(0);
      expect(autoSave.pending('variable:1')).toBeNull();
      expect(autoSave.isUnsaved('variable:1')).toBe(false);
    });
  });
});
