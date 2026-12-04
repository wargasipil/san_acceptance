import { Box, Button, CloseButton, Drawer, Field, Grid, Input, NativeSelect, Portal, TagsInput, Text, Textarea } from '@chakra-ui/react';
import { useContext, useEffect, useState } from 'react';
import type { Scenario } from '../gen/san/acceptance/v1/scenario_pb';
import { ScenarioStatus } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { statuses, statusLabel } from '../lib/format';
import { useApi } from '../lib/live';
import { Mono, Muted, tagStyle, TagColors } from '../ui/components';
import { notify } from '../ui/shell';
import { useProject } from './ProjectPage';

// Editor opens the drawer: a new scenario, or an existing one (with a status
// already picked when it came from the status menu).
export type Editor = { mode: 'new' } | { mode: 'edit'; scenario: Scenario; status?: ScenarioStatus };

interface Form {
  title: string;
  status: ScenarioStatus;
  tags: string[];
  situation: string;
  action: string;
  expected: string;
  note: string;
}

function initial(e: Editor): Form {
  if (e.mode === 'new') {
    return { title: '', status: ScenarioStatus.PROPOSED, tags: [], situation: '', action: '', expected: '', note: '' };
  }
  const s = e.scenario;
  return {
    title: s.title,
    status: e.status ?? s.status,
    tags: [...s.tags],
    situation: s.situation,
    action: s.action,
    expected: s.expected,
    note: '',
  };
}

const sameTags = (a: string[], b: string[]) => a.length === b.length && a.every((x, i) => x === b[i]);

// EditDrawer edits a scenario from the right, over the current view. Save
// sends only the fields that changed (UpdateScenario); a status change asks
// for an optional note that goes into the decision log. New scenario uses
// the same drawer (CreateScenario).
export function EditDrawer({
  editor,
  onClose,
  onSaved,
}: {
  editor: Editor | null;
  onClose(): void;
  onSaved(sc: Scenario, created: boolean): void;
}) {
  const { t, tx } = useT();
  const api = useApi();
  const { projectId, config } = useProject();
  const colors = useContext(TagColors);
  const [form, setForm] = useState<Form | null>(null);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setForm(editor ? initial(editor) : null);
    setError(undefined);
  }, [editor]);

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => (f ? { ...f, [k]: v } : f));
  const orig = editor?.mode === 'edit' ? editor.scenario : undefined;
  const statusChanged = !!orig && !!form && form.status !== orig.status;

  const save = async () => {
    if (!editor || !form) return;
    const title = form.title.trim();
    if (!title) {
      setError(t('edit.titleRequired'));
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      if (editor.mode === 'new') {
        const res = await api.scenarios.createScenario({
          projectId,
          title,
          tags: form.tags,
          situation: form.situation,
          action: form.action,
          expected: form.expected,
          status: form.status,
        });
        notify(t('edit.created', { id: res.scenario!.id }), 'success');
        onSaved(res.scenario!, true);
        return;
      }
      const s = editor.scenario;
      const req = {
        projectId,
        scenarioId: s.id,
        title: title !== s.title ? title : undefined,
        tags: !sameTags(form.tags, s.tags) ? { tags: form.tags } : undefined,
        situation: form.situation !== s.situation ? form.situation : undefined,
        action: form.action !== s.action ? form.action : undefined,
        expected: form.expected !== s.expected ? form.expected : undefined,
        status: form.status !== s.status ? form.status : undefined,
        note: form.status !== s.status ? form.note.trim() : '',
      };
      const changed = [req.title, req.tags, req.situation, req.action, req.expected, req.status].some((v) => v !== undefined);
      if (!changed) {
        setError(t('edit.noChange'));
        return;
      }
      const res = await api.scenarios.updateScenario(req);
      notify(t('edit.saved', { id: s.id }), 'success');
      onSaved(res.scenario!, false);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Drawer.Root open={!!editor} onOpenChange={(e) => !e.open && onClose()} size="md" placement="end">
      <Portal>
        <Drawer.Backdrop />
        <Drawer.Positioner>
          <Drawer.Content data-testid="edit-drawer" maxW="470px">
            <Drawer.Header borderBottomWidth="1px" borderColor="border" py="16px">
              <Drawer.Title fontSize="16px">
                {editor?.mode === 'edit' ? (
                  tx('edit.title', { id: <Mono fontSize="16px">{editor.scenario.id}</Mono> })
                ) : (
                  t('edit.newTitle')
                )}
              </Drawer.Title>
            </Drawer.Header>
            {form && (
              <Drawer.Body py="18px">
                <Field.Root mb="14px" required>
                  <Field.Label fontSize="12px">{t('edit.fTitle')}</Field.Label>
                  <Input size="sm" value={form.title} onChange={(e) => set('title', e.target.value)} data-testid="edit-title" />
                </Field.Root>
                <Grid templateColumns="1fr 1fr" gap="12px">
                  <Field.Root mb="14px">
                    <Field.Label fontSize="12px">
                      {t('edit.status')}
                      {statusChanged && <Muted fontWeight="normal">{t('edit.was', { status: statusLabel(t, orig!.status) })}</Muted>}
                    </Field.Label>
                    <NativeSelect.Root size="sm">
                      <NativeSelect.Field
                        value={String(form.status)}
                        onChange={(e) => set('status', Number(e.target.value) as ScenarioStatus)}
                        data-testid="edit-status"
                      >
                        {statuses.map((s) => (
                          <option key={s} value={String(s)}>
                            {statusLabel(t, s)}
                          </option>
                        ))}
                      </NativeSelect.Field>
                      <NativeSelect.Indicator />
                    </NativeSelect.Root>
                  </Field.Root>
                  <Field.Root mb="14px">
                    <TagsInput.Root
                      size="sm"
                      value={form.tags}
                      onValueChange={(d) => set('tags', d.value.map((v) => v.trim()).filter(Boolean))}
                      addOnPaste
                      delimiter=","
                      editable={false}
                    >
                      <TagsInput.Label fontSize="12px">{t('edit.tags')}</TagsInput.Label>
                      <TagsInput.Control>
                        {form.tags.map((tag, i) => (
                          <TagsInput.Item key={tag} index={i} value={tag}>
                            <TagsInput.ItemPreview {...tagStyle(tag, colors)} borderRadius="full">
                              <TagsInput.ItemText>{tag}</TagsInput.ItemText>
                              <TagsInput.ItemDeleteTrigger aria-label={t('edit.removeTag', { tag })} />
                            </TagsInput.ItemPreview>
                          </TagsInput.Item>
                        ))}
                        <TagsInput.Input placeholder={t('edit.addTag')} data-testid="edit-tags" />
                      </TagsInput.Control>
                    </TagsInput.Root>
                  </Field.Root>
                </Grid>
                <Field.Root mb="14px">
                  <Field.Label fontSize="12px">{t('scenario.situation')}</Field.Label>
                  <Textarea size="sm" rows={2} value={form.situation} onChange={(e) => set('situation', e.target.value)} data-testid="edit-situation" />
                </Field.Root>
                <Field.Root mb="14px">
                  <Field.Label fontSize="12px">{t('scenario.action')}</Field.Label>
                  <Textarea size="sm" rows={2} value={form.action} onChange={(e) => set('action', e.target.value)} data-testid="edit-action" />
                </Field.Root>
                <Field.Root mb="14px">
                  <Field.Label fontSize="12px">{t('scenario.expected')}</Field.Label>
                  <Textarea size="sm" rows={3} value={form.expected} onChange={(e) => set('expected', e.target.value)} data-testid="edit-expected" />
                </Field.Root>
                {statusChanged && (
                  <Box bg="green.subtle" borderWidth="1px" borderColor="green.muted" borderRadius="lg" p="12px" data-testid="status-note-box">
                    <Text fontSize="13px" fontWeight="semibold" mb="6px">
                      {t('edit.statusChange', { from: statusLabel(t, orig!.status), to: statusLabel(t, form.status) })}
                    </Text>
                    <Textarea
                      size="sm"
                      rows={2}
                      bg="bg"
                      placeholder={t('edit.note')}
                      value={form.note}
                      onChange={(e) => set('note', e.target.value)}
                      data-testid="edit-note"
                    />
                  </Box>
                )}
                {error && (
                  <Text color="red.fg" fontSize="13px" mt="3" data-testid="edit-error">
                    {error}
                  </Text>
                )}
              </Drawer.Body>
            )}
            <Drawer.Footer borderTopWidth="1px" borderColor="border" py="14px" gap="8px">
              <Muted flex="1">
                {editor?.mode === 'edit' ? (
                  tx('edit.savesTo', { file: <Mono>{editor.scenario.file}</Mono> })
                ) : (
                  tx('edit.newFile', { folder: <Mono>{config?.scenarios || 'acceptance'}/</Mono> })
                )}
              </Muted>
              <Button size="sm" variant="outline" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <Button size="sm" onClick={save} loading={busy} data-testid="edit-save">
                {t('common.save')}
              </Button>
            </Drawer.Footer>
            <Drawer.CloseTrigger asChild>
              <CloseButton size="sm" />
            </Drawer.CloseTrigger>
          </Drawer.Content>
        </Drawer.Positioner>
      </Portal>
    </Drawer.Root>
  );
}
