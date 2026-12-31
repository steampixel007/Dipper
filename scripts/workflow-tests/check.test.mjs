import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { Evaluator, Lexer, Parser, data } from '@actions/expressions';
import { parse } from 'yaml';

function workflow(file) {
  return parse(readFileSync(new URL('../../.github/workflows/' + file, import.meta.url), 'utf8'));
}

const check = workflow('check.yml');
const race = workflow('race.yml');
const platforms = ['macos-latest', 'ubuntu-24.04', 'windows-latest'];
const cancelled = {
  name: 'cancelled', minArgs: 0, maxArgs: 0,
  call: () => new data.BooleanData(false),
};

function evaluate(expression, context) {
  const source = expression.trim().replace(/^\$\{\{|\}\}$/g, '');
  const tokens = new Lexer(source).lex().tokens;
  const tree = new Parser(tokens, Object.keys(context), [cancelled]).parse();
  const values = JSON.parse(JSON.stringify(context), data.reviver);
  return new Evaluator(tree, values, new Map([['cancelled', cancelled]])).evaluate();
}

function fixture(t, files) {
  const cwd = mkdtempSync(join(tmpdir(), 'dipper-ci-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const git = (...args) => execFileSync('git', args, {
    cwd, encoding: 'utf8', env: { PATH: process.env.PATH, HOME: cwd },
  }).trim();
  function commit(changes) {
    for (const [name, content] of Object.entries(changes)) {
      const path = join(cwd, name);
      mkdirSync(dirname(path), { recursive: true });
      if (content === null) rmSync(path);
      else writeFileSync(path, content);
    }
    git('add', '-A');
    git('-c', 'user.name=CI', '-c', 'user.email=ci@example.org', '-c', 'commit.gpgsign=false',
        'commit', '-qm', 'fixture');
  }
  git('init', '-q');
  commit({ 'cmd/dipper/main.go': 'package main', 'README.md': 'Dipper' });
  const base = git('rev-parse', 'HEAD');
  commit(files);
  return { cwd, base };
}

function scopeOutputs(cwd, github) {
  const scope = check.jobs.scope;
  if (!evaluate(scope.if, { github }).value) return {};

  const diff = scope.steps.find(step => step.id === 'diff');
  const output = join(cwd, '.git', 'outputs');
  writeFileSync(output, '');
  execFileSync('bash', ['-eo', 'pipefail', '-c', diff.run], {
    cwd,
    env: {
      PATH: process.env.PATH,
      GITHUB_EVENT_NAME: github.event_name,
      GITHUB_OUTPUT: output,
      BEFORE: evaluate(diff.env.BEFORE, { github }).coerceString(),
    },
  });
  const lines = readFileSync(output, 'utf8').trim().split('\n').filter(Boolean);
  const outputs = Object.fromEntries(lines.map(line => line.split('=')));
  const steps = { diff: { outputs } };
  return { mode: evaluate(scope.outputs.mode, { steps }).coerceString() };
}

test('branch protection receives three named checks and only optional triggers filter paths', () => {
  const names = Object.values(check.jobs).filter(job => job.name).map(job => job.name);
  assert.deepEqual(names.sort(), platforms.map(os => 'test (' + os + ')'));
  assert.equal(check.on.pull_request, null);
  assert.ok('workflow_call' in check.on);
  assert.ok('workflow_dispatch' in race.on);
  assert.deepEqual(check.on.push['paths-ignore'], ['docs/**', '**.md']);
  assert.deepEqual(race.on.pull_request['paths-ignore'], check.on.push['paths-ignore']);
});

const pr = 'refs/pull/211/merge';
const main = 'refs/heads/main';
const notes = { 'docs/releases/v0.4.2.md': 'Release notes' };
const scenarios = [
  ['new release notes', pr, notes, []],
  ['updated README', pr, { 'README.md': 'Edited' }, []],
  ['nested Markdown', pr, { '.github/ISSUE_TEMPLATE/bug.md': 'Bug' }, []],
  ['docs with an image', pr, { ...notes, 'docs/assets/ui.png': 'image' }, []],
  ['mixed PR', pr, { ...notes, 'cmd/dipper/main.go': 'package changed' }, platforms],
  ['workflow change', pr, { '.github/workflows/check.yml': 'name: CI' }, platforms],
  ['code moved into docs', pr, { 'cmd/dipper/main.go': null, 'docs/main.go': 'package main' }, platforms],
  ['ordinary push', main, { 'cmd/dipper/main.go': 'package changed' }, ['ubuntu-24.04']],
  ['dependencies', main, { 'go.mod': 'module example.org/app' }, platforms],
  ['build script', main, { 'scripts/build.sh': 'exit 0' }, platforms],
  ['missing PR base', pr, notes, platforms, true],
  ['missing push base', main, { 'cmd/dipper/main.go': 'package changed' }, platforms, true],
  ['release call', 'refs/tags/v0.4.2', notes, platforms],
];

for (const [name, ref, files, expected, missingBase] of scenarios) {
  test(name, t => {
    const { cwd, base } = fixture(t, files);
    const before = missingBase ? '0'.repeat(40) : base;
    const github = ref === pr
      ? { ref, event_name: 'pull_request', event: { pull_request: { base: { sha: before } } } }
      : { ref, event_name: 'push', event: { before } };
    const needs = { scope: { outputs: scopeOutputs(cwd, github) } };
    const scheduled = Object.values(check.jobs)
      .filter(job => job.needs === 'scope' && evaluate(job.if, { github, needs }).value)
      .map(job => job['runs-on']);
    assert.deepEqual(scheduled.sort(), expected);
  });
}
