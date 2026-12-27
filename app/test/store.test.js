const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { beforeEach, test } = require('node:test')
const store = require('../src/store')

let projectsDir
let sourceDir

beforeEach(() => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'clarity-store-'))
  projectsDir = path.join(root, 'projects')
  sourceDir = path.join(root, 'source')
  fs.mkdirSync(sourceDir)
})

const createTask = (input) => store.createTask(projectsDir, { description: 'Echo service!\nIn Go', sourceDir, ...input })

function writeSubTask(taskDir, slug, content) {
  const text = typeof content === 'string' ? content : JSON.stringify(content)
  fs.writeFileSync(path.join(taskDir, `sub-task-${slug}.json`), text)
}

test('no projects directory means no projects', () => {
  assert.deepEqual(store.listProjects(projectsDir), [])
})

test('creates a task with readable id in the project of its path', () => {
  const taskDir = store.createTask(projectsDir, { description: 'Echo service!\nIn Go', sourceDir }, new Date('2026-01-02T03:04:05Z'))
  const [project] = store.listProjects(projectsDir)
  assert.equal(project.path, fs.realpathSync(sourceDir))
  assert.match(path.basename(project.dir), /^source-[0-9a-f]{8}$/)
  assert.equal(taskDir, path.join(project.dir, 'tasks/20260102-030405-echo-service'))
  const [task] = project.tasks
  assert.equal(task.dir, taskDir)
  assert.equal(task.title, 'Echo service!')
  assert.equal(task.description, 'Echo service!\nIn Go')
  assert.equal(task.status, 'idle')
  assert.equal(store.sourceDirOf(taskDir), project.path)
})

test('draft becomes a normal task once and keeps its content', () => {
  const taskDir = createTask({ draft: true, auto: false, requireReview: true, attachments: [pasted('notes.txt', 'notes')] })
  assert.equal(store.readState(taskDir).requireReview, true)
  const draft = store.readState(taskDir)
  assert.equal(draft.status, 'draft')
  assert.equal(store.listProjects(projectsDir)[0].tasks[0].status, 'draft')
  store.implementDraft(taskDir)
  assert.deepEqual(store.readState(taskDir), { ...draft, status: 'idle' })
  assert.throws(() => store.implementDraft(taskDir), /not a draft/)
})

test('changes the description and title of a draft, but not its id and directory', () => {
  const taskDir = createTask({ draft: true, auto: false, attachments: [pasted('notes.txt', 'notes')] })
  const draft = store.readState(taskDir)
  store.describeDraft(taskDir, '\n  Ping service \nIn Rust\n\n')
  assert.deepEqual(store.readState(taskDir), { ...draft, title: 'Ping service', description: 'Ping service \nIn Rust' })
  const [task] = store.listProjects(projectsDir)[0].tasks
  assert.equal(task.dir, taskDir)
  assert.equal(task.title, 'Ping service')
})

test('blank description of a draft is rejected and the last one is kept', () => {
  const taskDir = createTask({ draft: true })
  const draft = store.readState(taskDir)
  for (const blank of ['', ' \n\t', undefined]) {
    assert.throws(() => store.describeDraft(taskDir, blank), /Description is empty/)
  }
  assert.deepEqual(store.readState(taskDir), draft)
})

test('only the description of a draft can be changed', () => {
  const taskDir = createTask({ draft: true })
  store.implementDraft(taskDir)
  for (const status of ['idle', 'running', 'interrupted', 'failed']) {
    const state = store.updateState(taskDir, { status })
    assert.throws(() => store.describeDraft(taskDir, 'Ping service'), /not a draft/)
    assert.deepEqual(store.readState(taskDir), state)
  }
})

test('only a draft can be implemented', () => {
  const taskDir = createTask()
  for (const status of ['idle', 'running', 'interrupted', 'failed']) {
    const state = store.updateState(taskDir, { status })
    assert.throws(() => store.implementDraft(taskDir), /not a draft/)
    assert.deepEqual(store.readState(taskDir), state)
  }
})

test('short name saved by the agent replaces the title, but not the state', () => {
  const taskDir = createTask()
  const titleWith = (content) => {
    fs.writeFileSync(path.join(taskDir, 'title.txt'), content)
    return store.readTask(taskDir).title
  }
  assert.equal(store.readTask(taskDir).title, 'Echo service!')
  assert.equal(titleWith('Add echo service\n'), 'Add echo service')
  assert.equal(store.listProjects(projectsDir)[0].tasks[0].title, 'Add echo service')
  assert.equal(titleWith(''), 'Echo service!')
  assert.equal(titleWith(' \n\n'), 'Echo service!')
  assert.equal(titleWith('\n  Add echo service \r\nMore text\n'), 'Add echo service')
  assert.equal(titleWith('x'.repeat(100)), 'x'.repeat(80))
  assert.equal(store.readState(taskDir).title, 'Echo service!')
})

test('different spellings of a path are one project', () => {
  const link = path.join(path.dirname(sourceDir), 'link')
  fs.symlinkSync(sourceDir, link)
  createTask({ description: 'a' })
  createTask({ description: 'b', sourceDir: `${sourceDir}/` })
  createTask({ description: 'c', sourceDir: link })
  const projects = store.listProjects(projectsDir)
  assert.equal(projects.length, 1)
  assert.equal(projects[0].tasks.length, 3)
})

test('same directory name in different places means different projects, last used first', () => {
  const other = path.join(path.dirname(sourceDir), 'nested/source')
  fs.mkdirSync(other, { recursive: true })
  const create = (directory, time) =>
    store.createTask(projectsDir, { description: 'x', sourceDir: directory }, new Date(time))
  const paths = () => store.listProjects(projectsDir).map((project) => project.path)
  create(sourceDir, '2026-01-01')
  create(other, '2026-01-02')
  assert.deepEqual(paths(), [other, sourceDir].map((directory) => fs.realpathSync(directory)))
  create(sourceDir, '2026-01-03')
  assert.deepEqual(paths(), [sourceDir, other].map((directory) => fs.realpathSync(directory)))
})

test('new task keeps the project state', () => {
  createTask({ description: 'a' })
  store.updateState(store.listProjects(projectsDir)[0].dir, { collapsed: true })
  createTask({ description: 'b' })
  assert.equal(store.listProjects(projectsDir)[0].collapsed, true)
})

function writeNewProject(content) {
  const projectDir = store.createProject(projectsDir, sourceDir)
  fs.writeFileSync(store.newProjectFileOf(projectDir), JSON.stringify(content))
  return projectDir
}

test('project without a new project file gets no task', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  assert.equal(store.createNewProjectTask(projectsDir, projectDir), null)
  assert.deepEqual(store.listProjects(projectsDir)[0].tasks, [])
})

test('new project file creates one manual task with the brief attached', () => {
  store.updateSettings(path.dirname(projectsDir), { requireReview: true })
  fs.writeFileSync(path.join(sourceDir, 'brief.pdf'), 'brief')
  const projectDir = writeNewProject({ description: 'Implement my-service\nAn echo API', files: ['brief.pdf'] })

  const taskDir = store.createNewProjectTask(projectsDir, projectDir)
  assert.equal(store.projectDirOf(taskDir), projectDir)
  const state = store.readState(taskDir)
  assert.equal(state.title, 'Implement my-service')
  assert.equal(state.requireReview, true)
  assert.equal(state.auto, false)
  assert.equal(state.status, 'idle')
  assert.deepEqual(state.attachments, ['brief.pdf'])
  assert.equal(fs.readFileSync(store.attachmentPath(taskDir, 'brief.pdf'), 'utf8'), 'brief')
  assert.equal(store.readState(projectDir).newProjectTask, path.basename(taskDir))

  assert.equal(store.createNewProjectTask(projectsDir, projectDir), null)
  assert.equal(store.listProjects(projectsDir)[0].tasks.length, 1)
})

test('new project task gets the project spec attached first, under a fixed name', () => {
  fs.writeFileSync(path.join(sourceDir, 'project-spec.md'), 'brief')
  const projectDir = writeNewProject({ description: 'Implement my-service', files: ['project-spec.md'] })
  fs.writeFileSync(path.join(projectDir, 'spec.md'), '# my-service')

  const taskDir = store.createNewProjectTask(projectsDir, projectDir)
  assert.deepEqual(store.readState(taskDir).attachments, ['project-spec.md', 'project-spec-2.md'])
  assert.equal(fs.readFileSync(store.attachmentPath(taskDir, 'project-spec.md'), 'utf8'), '# my-service')
  assert.equal(fs.readFileSync(store.attachmentPath(taskDir, 'project-spec-2.md'), 'utf8'), 'brief')
})

test('new project task gets a JSON project spec under its extension', () => {
  const projectDir = writeNewProject({ description: 'Implement my-service' })
  const brief = JSON.stringify({ questions: [{ id: 'Q1', status: 'open' }] })
  fs.writeFileSync(store.specOf(projectDir), brief)

  const taskDir = store.createNewProjectTask(projectsDir, projectDir)
  assert.equal(fs.readFileSync(store.attachmentPath(taskDir, 'project-spec.json'), 'utf8'), brief)
})

test('new project file may name only files inside the project', () => {
  const projectDir = writeNewProject({ description: 'Implement my-service', files: ['../outside.txt'] })
  assert.throws(() => store.createNewProjectTask(projectsDir, projectDir), /outside the project/)
  assert.equal(store.readState(projectDir).newProjectTask, undefined)
})

test('settings have defaults and survive partial updates', () => {
  const clarityHome = path.join(path.dirname(sourceDir), 'home')
  assert.deepEqual(store.readSettings(clarityHome), {
    auto: true,
    requireReview: false,
    featureBranch: false,
    hideCompleted: false,
    hideSubTaskDetails: false,
    hideEmptyColumns: true,
    logOpen: true,
    logHeight: 220,
  })
  store.updateSettings(clarityHome, { auto: false })
  store.updateSettings(clarityHome, { hideCompleted: true })
  store.updateSettings(clarityHome, { hideSubTaskDetails: true })
  store.updateSettings(clarityHome, { hideEmptyColumns: false })
  store.updateSettings(clarityHome, { logOpen: false, logHeight: 300 })
  assert.deepEqual(store.readSettings(clarityHome), {
    auto: false,
    requireReview: false,
    featureBranch: false,
    hideCompleted: true,
    hideSubTaskDetails: true,
    hideEmptyColumns: false,
    logOpen: false,
    logHeight: 300,
  })
})

test('converts the saved showSubTaskDetails to hideSubTaskDetails', () => {
  const clarityHome = path.dirname(sourceDir)
  const file = path.join(clarityHome, 'state.json')
  for (const showSubTaskDetails of [true, false]) {
    fs.writeFileSync(file, JSON.stringify({ showSubTaskDetails }))
    const settings = store.readSettings(clarityHome)
    assert.equal(settings.hideSubTaskDetails, !showSubTaskDetails)
    assert.ok(!('showSubTaskDetails' in settings))
    store.updateSettings(clarityHome, { auto: false })
    const saved = JSON.parse(fs.readFileSync(file, 'utf8'))
    assert.equal(saved.hideSubTaskDetails, !showSubTaskDetails)
    assert.ok(!('showSubTaskDetails' in saved))
  }
})

test('rejects invalid input', () => {
  assert.throws(() => createTask({ description: ' ' }), /Description is empty/)
  assert.throws(() => createTask({ sourceDir: 'relative' }), /absolute/)
  assert.throws(() => createTask({ sourceDir: '/no/such/dir' }), /Not a directory/)
  assert.deepEqual(store.listProjects(projectsDir), [])
})

const attachmentsOf = (taskDir) => {
  const directory = path.join(taskDir, 'attachments')
  return fs.readdirSync(directory).sort().map((name) => [name, fs.readFileSync(path.join(directory, name), 'utf8')])
}

function writeSource(name, text) {
  const file = path.join(sourceDir, name)
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, text)
  return { name: path.basename(name), path: file }
}

const pasted = (name, text) => ({ name, data: new Uint8Array(Buffer.from(text)) })

test('copies attached files and writes pasted ones to the task', () => {
  const taskDir = createTask({ attachments: [writeSource('notes.txt', 'notes'), pasted('image.png', 'pixels')] })
  assert.deepEqual(attachmentsOf(taskDir), [['image.png', 'pixels'], ['notes.txt', 'notes']])
  assert.deepEqual(store.readState(taskDir).attachments, ['notes.txt', 'image.png'])
  assert.deepEqual(
    store.attachmentPaths(taskDir),
    ['notes.txt', 'image.png'].map((name) => path.join(taskDir, 'attachments', name)),
  )
  assert.equal(fs.readFileSync(path.join(sourceDir, 'notes.txt'), 'utf8'), 'notes')
})

test('task without attachments has no directory for them', () => {
  const taskDir = createTask()
  assert.ok(!fs.existsSync(path.join(taskDir, 'attachments')))
  assert.deepEqual(store.attachmentPaths(taskDir), [])
})

test('finds the file of an attachment only by its name in the task', () => {
  const taskDir = createTask({ attachments: [pasted('notes.txt', 'notes'), pasted('gone.txt', 'gone')] })
  fs.rmSync(path.join(taskDir, 'attachments', 'gone.txt'))
  fs.writeFileSync(path.join(taskDir, 'attachments', 'other.txt'), 'not attached')
  assert.equal(store.attachmentPath(taskDir, 'notes.txt'), path.join(taskDir, 'attachments', 'notes.txt'))
  assert.throws(() => store.attachmentPath(taskDir, 'other.txt'), /Unknown attachment: other\.txt/)
  assert.throws(() => store.attachmentPath(taskDir, '../state.json'), /Unknown attachment/)
  assert.throws(() => store.attachmentPath(taskDir, 'gone.txt'), /File not found: .*gone\.txt/)
})

test('task without attachments has no attachment to find', () => {
  const taskDir = createTask()
  assert.throws(() => store.attachmentPath(taskDir, 'notes.txt'), /Unknown attachment/)
  store.updateState(taskDir, { attachments: undefined })
  assert.throws(() => store.attachmentPath(taskDir, 'notes.txt'), /Unknown attachment/)
})

test('opens the original of an attached file before the task exists', () => {
  const attachment = writeSource('notes.txt', 'notes')
  assert.equal(store.unsavedAttachmentPath(attachment), attachment.path)
  fs.rmSync(attachment.path)
  assert.throws(() => store.unsavedAttachmentPath(attachment), /File not found: .*notes\.txt/)
  assert.throws(() => store.unsavedAttachmentPath({ name: 'source', path: sourceDir }), /Only files can be attached/)
})

test('opens pasted data as a separate temporary copy with a safe name', () => {
  const copies = ['image.png', 'image.png', '../../evil.png'].map((name) => store.unsavedAttachmentPath(pasted(name, 'pixels')))
  try {
    assert.deepEqual(copies.map((copy) => path.basename(copy)), ['image.png', 'image.png', 'evil.png'])
    assert.equal(new Set(copies).size, copies.length)
    for (const copy of copies) {
      assert.equal(path.dirname(path.dirname(copy)), path.resolve(os.tmpdir()))
      assert.equal(fs.readFileSync(copy, 'utf8'), 'pixels')
    }
  } finally {
    copies.forEach((copy) => fs.rmSync(path.dirname(copy), { recursive: true }))
  }
})

test('attachments with equal names get a free suffix', () => {
  const taskDir = createTask({
    attachments: [
      writeSource('a/image.png', '1'),
      pasted('image-2.png', '2'),
      writeSource('b/image.png', '3'),
      pasted('image.png', '4'),
      pasted('LICENSE', '5'),
      pasted('LICENSE', '6'),
    ],
  })
  assert.deepEqual(store.readState(taskDir).attachments, [
    'image.png',
    'image-2.png',
    'image-3.png',
    'image-4.png',
    'LICENSE',
    'LICENSE-2',
  ])
  assert.deepEqual(attachmentsOf(taskDir).map(([, text]) => text).sort(), ['1', '2', '3', '4', '5', '6'])
})

test('attachments whose names differ only in case do not overwrite each other', () => {
  const taskDir = createTask({ attachments: [pasted('Image.png', '1'), pasted('image.png', '2')] })
  assert.deepEqual(attachmentsOf(taskDir).map(([, text]) => text).sort(), ['1', '2'])
})

test('attachment names cannot leave the attachments directory or break lines', () => {
  const names = ['../../evil.txt', '/etc/passwd', '..', '', 'two\nlines.txt']
  const taskDir = createTask({ attachments: names.map((name) => pasted(name, 'x')) })
  assert.deepEqual(store.readState(taskDir).attachments, ['evil.txt', 'passwd', 'attachment', 'attachment-2', 'two-lines.txt'])
  assert.equal(attachmentsOf(taskDir).length, names.length)
})

test('folder or missing file is rejected before anything is created', () => {
  const missing = { name: 'gone.txt', path: path.join(sourceDir, 'gone.txt') }
  const valid = writeSource('notes.txt', 'notes')
  assert.throws(() => createTask({ attachments: [valid, missing] }), /File not found: .*gone\.txt/)
  assert.throws(() => createTask({ attachments: [valid, { name: 'source', path: sourceDir }] }), /Only files can be attached/)
  assert.deepEqual(store.listProjects(projectsDir), [])
})

test('failure to save an attachment leaves no task directory', () => {
  assert.throws(() => createTask({ attachments: [pasted('ok.txt', 'ok'), { name: 'broken.txt' }] }))
  const [project] = store.listProjects(projectsDir)
  assert.deepEqual(fs.readdirSync(path.join(project.dir, 'tasks')), [])
})

test('attaches files to a draft, also to one that has some already', () => {
  const taskDir = createTask({ draft: true })
  const draft = store.readState(taskDir)
  store.attachToDraft(taskDir, [writeSource('a/notes.txt', '1'), pasted('image.png', '2')])
  store.attachToDraft(taskDir, [writeSource('b/notes.txt', '3'), pasted('../image.png', '4')])
  const attachments = ['notes.txt', 'image.png', 'notes-2.txt', 'image-2.png']
  assert.deepEqual(store.readState(taskDir), { ...draft, attachments })
  assert.deepEqual(attachmentsOf(taskDir), [['image-2.png', '4'], ['image.png', '2'], ['notes-2.txt', '3'], ['notes.txt', '1']])
  store.implementDraft(taskDir)
  assert.deepEqual(store.attachmentPaths(taskDir), attachments.map((name) => path.join(taskDir, 'attachments', name)))
})

test('attaching a file again whose copy was deleted lists it once', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'old')] })
  fs.rmSync(path.join(taskDir, 'attachments', 'notes.txt'))
  store.attachToDraft(taskDir, [pasted('notes.txt', 'new')])
  assert.deepEqual(store.readState(taskDir).attachments, ['notes.txt'])
  assert.deepEqual(attachmentsOf(taskDir), [['notes.txt', 'new']])
})

test('removes only the copy of an attachment from a draft', () => {
  const source = writeSource('notes.txt', 'notes')
  const taskDir = createTask({ draft: true, attachments: [source, pasted('image.png', 'pixels')] })
  const draft = store.readState(taskDir)
  store.detachFromDraft(taskDir, 'notes.txt')
  assert.deepEqual(store.readState(taskDir), { ...draft, attachments: ['image.png'] })
  assert.deepEqual(attachmentsOf(taskDir), [['image.png', 'pixels']])
  assert.equal(fs.readFileSync(source.path, 'utf8'), 'notes')
})

test('only listed attachments can be removed from a draft', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'notes')] })
  fs.writeFileSync(path.join(taskDir, 'attachments', 'other.txt'), 'not attached')
  for (const name of ['other.txt', '../state.json', '', undefined]) {
    assert.throws(() => store.detachFromDraft(taskDir, name), /Unknown attachment/)
  }
  assert.deepEqual(store.readState(taskDir).attachments, ['notes.txt'])
  assert.deepEqual(attachmentsOf(taskDir), [['notes.txt', 'notes'], ['other.txt', 'not attached']])
})

test('attachment whose copy is gone can be removed from a draft', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('gone.txt', 'gone')] })
  fs.rmSync(path.join(taskDir, 'attachments', 'gone.txt'))
  store.detachFromDraft(taskDir, 'gone.txt')
  assert.deepEqual(store.readState(taskDir).attachments, [])
})

test('files of a task that is not a draft cannot be changed', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'notes')] })
  store.implementDraft(taskDir)
  for (const status of ['idle', 'running', 'failed', 'interrupted']) {
    const state = store.updateState(taskDir, { status })
    assert.throws(() => store.attachToDraft(taskDir, [pasted('image.png', 'pixels')]), /not a draft/)
    assert.throws(() => store.detachFromDraft(taskDir, 'notes.txt'), /not a draft/)
    assert.deepEqual(store.readState(taskDir), state)
  }
  assert.deepEqual(attachmentsOf(taskDir), [['notes.txt', 'notes']])
})

test('rejected or failed files leave a draft as it was', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'notes')] })
  const draft = store.readState(taskDir)
  const valid = writeSource('valid.txt', 'valid')
  const failures = [
    [{ name: 'gone.txt', path: path.join(sourceDir, 'gone.txt') }, /File not found: .*gone\.txt/],
    [{ name: 'source', path: sourceDir }, /Only files can be attached/],
    [{ name: 'broken.txt' }, /data/],
  ]
  for (const [attachment, message] of failures) {
    assert.throws(() => store.attachToDraft(taskDir, [valid, attachment]), message)
    assert.deepEqual(store.readState(taskDir), draft)
    assert.deepEqual(attachmentsOf(taskDir), [['notes.txt', 'notes']])
  }
})

test('files and state of a draft stay consistent when one of them cannot be written', () => {
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'notes')] })
  const draft = store.readState(taskDir)
  const withReadOnly = (directory, action) => {
    fs.chmodSync(directory, 0o555)
    try {
      assert.throws(action, /EACCES/)
    } finally {
      fs.chmodSync(directory, 0o755)
    }
    assert.deepEqual(store.readState(taskDir), draft)
    assert.deepEqual(attachmentsOf(taskDir), [['notes.txt', 'notes']])
  }
  withReadOnly(taskDir, () => store.attachToDraft(taskDir, [pasted('image.png', 'pixels')]))
  withReadOnly(taskDir, () => store.detachFromDraft(taskDir, 'notes.txt'))
  withReadOnly(path.join(taskDir, 'attachments'), () => store.detachFromDraft(taskDir, 'notes.txt'))
})

test('sorts sub-tasks by priority and reports broken files', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'second', { state: 'todo', priority: 2 })
  writeSubTask(taskDir, 'first', { state: 'done', priority: 1 })
  writeSubTask(taskDir, 'broken', '{')
  writeSubTask(taskDir, 'odd', { state: 'paused' })
  const task = store.readTask(taskDir)
  assert.deepEqual(task.subTasks.map((subTask) => subTask.id), ['first', 'second'])
  assert.equal(task.problems.length, 2)
  assert.match(task.problems.join(), /sub-task-odd.json: unknown state "paused"/)
})

test('reads the removed state waiting as todo', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'waiting', dependsOn: ['b'] })
  const task = store.readTask(taskDir)
  assert.equal(task.subTasks[0].state, 'todo')
  assert.deepEqual(task.problems, [])
})

test('keeps only well-formed questions and defaults', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', {
    state: 'clarify',
    priority: 1,
    questions: [
      { id: 'Q1', text: 'Which stack?', options: ['Kotlin', '', 'Go', 7], default: 1 },
      { text: 'Which port?', default: 0 },
      { text: 'Which store?', options: ['SQLite'], default: 3 },
      { id: 'Q4', text: ' ', options: ['x'] },
      null,
      'Which language?',
    ],
  })
  writeSubTask(taskDir, 'b', { state: 'clarify', priority: 2, questions: 'Which stack?' })
  writeSubTask(taskDir, 'c', { state: 'todo', priority: 3 })
  const task = store.readTask(taskDir)
  assert.deepEqual(task.subTasks.map(({ questions }) => questions), [
    [
      { id: 'Q1', text: 'Which stack?', options: ['Kotlin', 'Go'], default: 1 },
      { id: null, text: 'Which port?', options: [], default: null },
      { id: null, text: 'Which store?', options: ['SQLite'], default: null },
    ],
    [],
    [],
  ])
  assert.deepEqual(task.problems, [])
})

test('question IDs of a sub-task are read from the spec of the task', () => {
  const taskDir = createTask()
  fs.writeFileSync(store.specOf(taskDir), JSON.stringify({
    questions: [
      { id: 'Q1', blocking: true, text: 'Which stack?', options: [{ text: 'Kotlin' }, { text: 'Go', default: true }], status: 'open' },
      { id: 'Q2', blocking: true, text: 'Which port?', options: [], status: 'open' },
    ],
  }))
  writeSubTask(taskDir, 'a', { state: 'clarify', questions: ['Q1', 'Q2', 'Q9', 'q1'] })
  assert.deepEqual(store.readTask(taskDir).subTasks[0].questions, [
    { id: 'Q1', text: 'Which stack?', options: ['Kotlin', 'Go'], default: 1 },
    { id: 'Q2', text: 'Which port?', options: [], default: null },
    { id: 'Q9', text: 'Not in the spec', options: [], default: null },
  ])
})

test('question IDs of a task with a Markdown or broken spec are kept', () => {
  const taskDir = createTask()
  fs.writeFileSync(path.join(taskDir, 'spec.md'), '# Echo')
  writeSubTask(taskDir, 'a', { state: 'clarify', questions: ['Q1', { id: 'Q2', text: 'Which port?' }] })
  assert.deepEqual(store.readTask(taskDir).subTasks[0].questions, [
    { id: 'Q1', text: 'Not in the spec', options: [], default: null },
    { id: 'Q2', text: 'Which port?', options: [], default: null },
  ])
  fs.writeFileSync(store.specOf(taskDir), '{')
  assert.equal(store.readTask(taskDir).subTasks[0].questions[0].text, 'Not in the spec')
})

test('keeps only known complexity levels', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo', priority: 1, complexity: 'hard' })
  writeSubTask(taskDir, 'b', { state: 'todo', priority: 2, complexity: 'extreme' })
  writeSubTask(taskDir, 'c', { state: 'todo', priority: 3 })
  const task = store.readTask(taskDir)
  assert.deepEqual(task.subTasks.map(({ complexity }) => complexity), ['hard', null, null])
  assert.deepEqual(task.problems, [])
})

test('accepts only the reply that the sub-task waits for', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'clarify' })
  const reply = (kind, text) => store.addReply(taskDir, { subTaskId: 'a', kind, text })
  assert.throws(() => reply('approve'), /does not need/)
  assert.throws(() => reply('answer', ' '), /empty/)
  assert.throws(() => store.addReply(taskDir, { subTaskId: 'b', kind: 'answer', text: 'x' }), /Unknown/)
  reply('answer', 'yes')
  assert.equal(store.readTask(taskDir).subTasks[0].replyPending, true)
  assert.equal(store.readState(taskDir).replies[0].start, false)
  assert.throws(() => reply('answer', 'again'), /not processed/)
})

test('start is accepted only in todo and needs no text', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  writeSubTask(taskDir, 'b', { state: 'done' })
  const start = (subTaskId) => store.addReply(taskDir, { subTaskId, kind: 'start' })
  start('a')
  assert.throws(() => start('b'), /does not need/)
  assert.deepEqual(store.readState(taskDir).replies.map(({ subTaskId }) => subTaskId), ['a'])
})

test('start all requests every todo once and switches to auto', () => {
  const taskDir = createTask({ auto: false })
  assert.equal(store.readState(taskDir).auto, false)
  writeSubTask(taskDir, 'a', { state: 'todo' })
  writeSubTask(taskDir, 'b', { state: 'todo' })
  writeSubTask(taskDir, 'c', { state: 'clarify' })
  store.addReply(taskDir, { subTaskId: 'a', kind: 'start' })
  store.startAll(taskDir)
  const { auto, replies } = store.readState(taskDir)
  assert.equal(auto, true)
  assert.deepEqual(replies.map(({ subTaskId, kind }) => [subTaskId, kind]), [['a', 'start'], ['b', 'start']])
})

test('clarify again is queued once and only for a task with todo or clarify', () => {
  const taskDir = createTask({ auto: false })
  const queue = () => store.readState(taskDir).replies.map(({ kind, status }) => [kind, status])
  assert.throws(() => store.requestClarification(taskDir), /No sub-task to clarify again/)
  for (const state of ['in_progress', 'review', 'done']) writeSubTask(taskDir, state, { state })
  assert.throws(() => store.requestClarification(taskDir), /No sub-task to clarify again/)
  assert.deepEqual(queue(), [])

  for (const state of ['todo', 'clarify']) {
    store.updateState(taskDir, { replies: [] })
    writeSubTask(taskDir, 'a', { state })
    store.requestClarification(taskDir)
    store.requestClarification(taskDir)
    assert.deepEqual(queue(), [['clarify-again', 'queued']])
  }

  const { replyPending, started } = store.readTask(taskDir).subTasks.find(({ id }) => id === 'a')
  assert.deepEqual({ replyPending, started }, { replyPending: false, started: false })
  assert.equal(store.startDecisions(store.readState(taskDir).replies).size, 0)

  store.updateState(taskDir, ({ replies }) => ({ replies: store.moveReplies(replies, 'queued', 'handled') }))
  store.requestClarification(taskDir)
  assert.deepEqual(queue(), [['clarify-again', 'handled'], ['clarify-again', 'queued']])
})

test('last decision of the user overrides the task mode', () => {
  const started = (auto, replies) => {
    const taskDir = createTask({ description: `x${Math.random()}`, auto })
    writeSubTask(taskDir, 'a', { state: 'todo' })
    store.updateState(taskDir, { replies: replies.map((reply) => ({ subTaskId: 'a', status: 'handled', ...reply })) })
    return store.readTask(taskDir).subTasks[0].started
  }
  const doIt = { kind: 'answer', start: true }
  const later = { kind: 'answer', start: false }
  assert.equal(started(true, []), true)
  assert.equal(started(false, []), false)
  assert.equal(started(false, [{ kind: 'answer' }]), false)
  assert.equal(started(false, [doIt]), true)
  assert.equal(started(true, [later]), false)
  assert.equal(started(true, [later, { kind: 'start' }]), true)
  assert.equal(started(false, [{ kind: 'start' }, later]), false)
  assert.equal(started(false, [{ kind: 'start' }, { kind: 'changes' }]), true)
})

test('answer leaves the sub-task unstarted, also in auto mode', () => {
  for (const auto of [true, false]) {
    const taskDir = createTask({ description: `x${auto}`, auto })
    writeSubTask(taskDir, 'a', { state: 'clarify' })
    store.addReply(taskDir, { subTaskId: 'a', kind: 'answer', text: 'Q1: Go' })
    writeSubTask(taskDir, 'a', { state: 'todo' })
    assert.equal(store.readTask(taskDir).subTasks[0].started, false)
  }
})

test('sent reply is pending until the agent updates the sub-task', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'clarify' })
  const setReply = (status, at) =>
    store.updateState(taskDir, { replies: [{ subTaskId: 'a', kind: 'answer', text: 'x', at, status }] })
  const pending = () => store.readTask(taskDir).subTasks[0].replyPending
  setReply('sent', Date.now() + 1000)
  assert.equal(pending(), true)
  setReply('sent', Date.now() - 60000)
  assert.equal(pending(), false)
  setReply('handled', Date.now() + 1000)
  assert.equal(pending(), false)
})

test('reply sent in the same millisecond as the last change of the sub-task is pending', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  const at = Date.now()
  const modifiedAt = (at + 0.5) / 1000
  fs.utimesSync(path.join(taskDir, 'sub-task-a.json'), modifiedAt, modifiedAt)
  assert.ok(store.readTask(taskDir).subTasks[0].updatedAt > at)
  const pendingWhenSentAt = (time) => {
    store.updateState(taskDir, { replies: [{ subTaskId: 'a', kind: 'start', text: '', at: time, status: 'sent' }] })
    return store.readTask(taskDir).subTasks[0].replyPending
  }
  assert.equal(pendingWhenSentAt(at), true)
  assert.equal(pendingWhenSentAt(at - 1), false)
})

test('changes only the description of a sub-task', () => {
  const taskDir = createTask()
  const content = { title: 'A', description: 'Old', state: 'todo', complexity: 'unknown', dependsOn: ['b'], extra: { kept: true } }
  writeSubTask(taskDir, 'a', content)
  const state = store.readState(taskDir)
  store.describeSubTask(taskDir, 'a', '\n New brief\nVerify: run it \n')
  const saved = JSON.parse(fs.readFileSync(path.join(taskDir, 'sub-task-a.json'), 'utf8'))
  assert.deepEqual(saved, { ...content, description: 'New brief\nVerify: run it' })
  assert.deepEqual(store.readState(taskDir), state)
})

test('description of a sub-task cannot be changed to blank, after todo or while a reply is pending', () => {
  const taskDir = createTask()
  const describe = (slug, text = 'New') => store.describeSubTask(taskDir, slug, text)
  const states = ['todo', 'clarify', 'in_progress', 'review', 'done']
  states.forEach((state) => writeSubTask(taskDir, state, { state, description: 'Old' }))
  for (const blank of ['', ' \n\t', undefined]) {
    assert.throws(() => store.describeSubTask(taskDir, 'todo', blank), /Description is empty/)
  }
  assert.throws(() => describe('unknown'), /Unknown sub-task/)
  states.slice(1).forEach((state) => assert.throws(() => describe(state), /not in To do/))
  store.addReply(taskDir, { subTaskId: 'todo', kind: 'start' })
  assert.throws(() => describe('todo'), /not processed/)
  assert.ok(store.readTask(taskDir).subTasks.every(({ description }) => description === 'Old'))
})

test('interrupted run does not make a processed reply pending again', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  store.addReply(taskDir, { subTaskId: 'a', kind: 'start' })
  assert.equal(store.readTask(taskDir).subTasks[0].replyPending, true)
  writeSubTask(taskDir, 'a', { state: 'in_progress' })
  assert.equal(store.readTask(taskDir).subTasks[0].replyPending, false)
})

test('sub-task in progress is stopped while the task does not run or if the user stopped it', () => {
  const taskDir = createTask()
  for (const id of ['a', 'b']) writeSubTask(taskDir, id, { state: 'in_progress' })
  writeSubTask(taskDir, 'c', { state: 'todo' })
  const stopped = () => store.readTask(taskDir).subTasks.filter((subTask) => subTask.stopped).map(({ id }) => id)
  assert.deepEqual(stopped(), ['a', 'b'])
  store.updateState(taskDir, { status: 'running' })
  assert.deepEqual(stopped(), [])
  store.markStopped(taskDir, ['a'])
  assert.deepEqual(stopped(), ['a'])
  store.markAllStopped(taskDir)
  assert.deepEqual(stopped(), ['a', 'b'])
  store.resumeAllStopped(taskDir)
  assert.deepEqual(stopped(), [])
})

test('only a stopped sub-task can be resumed, which is pending until it is sent', () => {
  const taskDir = createTask({ auto: false })
  writeSubTask(taskDir, 'a', { state: 'in_progress' })
  const resume = () => store.addReply(taskDir, { subTaskId: 'a', kind: 'resume' })
  const subTask = () => store.readTask(taskDir).subTasks[0]
  store.updateState(taskDir, { status: 'running' })
  assert.throws(resume, /not stopped/)
  store.markStopped(taskDir, ['a'])
  resume()
  assert.deepEqual(store.readState(taskDir).stoppedSubTasks, [])
  assert.equal(store.startDecisions(store.readState(taskDir).replies).size, 0)
  assert.deepEqual([subTask().replyPending, subTask().stopped], [true, false])
  assert.throws(resume, /not processed/)
  store.updateState(taskDir, ({ replies }) => ({ replies: store.moveReplies(replies, 'queued', 'sent') }))
  assert.deepEqual([subTask().replyPending, subTask().stopped], [false, false])

  store.markStopped(taskDir, ['a'])
  assert.deepEqual(store.readState(taskDir).replies.map(({ status }) => status), ['handled'])
  assert.equal(subTask().stopped, true)
})

test('mark of a stopped sub-task expires when it leaves in progress', () => {
  const taskDir = createTask()
  for (const id of ['a', 'b', 'c']) writeSubTask(taskDir, id, { state: 'in_progress' })
  store.markAllStopped(taskDir)
  writeSubTask(taskDir, 'a', { state: 'review' })
  writeSubTask(taskDir, 'b', '{ broken')
  assert.deepEqual(store.stillStopped(taskDir), ['b', 'c'])
})

test('work is left if a sub-task can move without the stopped ones and the user', () => {
  const workLeft = (others, change = {}) => {
    const taskDir = createTask({ description: `x${Math.random()}` })
    const subTasks = { a: { state: 'in_progress' }, ...others }
    Object.entries(subTasks).forEach(([id, content]) => writeSubTask(taskDir, id, content))
    store.updateState(taskDir, { status: 'running', stoppedSubTasks: ['a'], ...change })
    return store.hasWorkLeft(taskDir)
  }
  const reply = { subTaskId: 'b', at: Date.now() + 1000 }
  assert.equal(workLeft({}), false)
  assert.equal(workLeft({ b: { state: 'done' }, c: { state: 'review' }, d: { state: 'clarify' } }), false)
  assert.equal(workLeft({ b: { state: 'in_progress' } }), true)
  assert.equal(workLeft({ b: { state: 'todo' } }), true)
  assert.equal(workLeft({ b: { state: 'todo' } }, { auto: false }), false)
  assert.equal(workLeft({ b: { state: 'todo', dependsOn: ['a'] }, c: { state: 'todo', dependsOn: ['b'] } }), false)
  assert.equal(workLeft({ b: { state: 'review' }, c: { state: 'todo', dependsOn: ['b'] } }), false)
  assert.equal(workLeft({ b: { state: 'todo', dependsOn: ['a', 'c'] }, c: { state: 'todo', dependsOn: ['b'] } }), false)
  assert.equal(workLeft({ b: { state: 'clarify' } }, { replies: [{ ...reply, kind: 'answer', status: 'queued' }] }), true)
  assert.equal(workLeft({ b: { state: 'clarify' } }, { replies: [{ ...reply, kind: 'answer', status: 'handled' }] }), false)
  assert.equal(workLeft({}, { replies: [{ kind: 'clarify-again', at: Date.now() + 1000, status: 'sent' }] }), true)
  assert.equal(workLeft({}, { replies: [{ kind: 'clarify-again', at: Date.now() - 60000, status: 'sent' }] }), false)
})

test('task is rechecked until a sub-task moves on after the request', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  assert.equal(store.readTask(taskDir).rechecking, false)
  store.requestClarification(taskDir, Date.now() - 60000)
  assert.equal(store.readTask(taskDir).rechecking, true)
  writeSubTask(taskDir, 'a', { state: 'in_progress' })
  assert.equal(store.readTask(taskDir).rechecking, false)
})

test('records the creation time of new sub-tasks once, also of a file that is not valid yet', () => {
  const taskDir = createTask()
  const setModified = (slug, time) => fs.utimesSync(path.join(taskDir, `sub-task-${slug}.json`), time, time)
  const times = () =>
    Object.fromEntries(store.readTask(taskDir).subTasks.map(({ id, createdAt, updatedAt }) => [id, [createdAt, updatedAt]]))
  const [first, second] = [new Date('2026-01-02T03:04:05Z'), new Date('2026-01-03T03:04:05Z')]

  writeSubTask(taskDir, 'old', { state: 'todo', createdAt: 1 })
  setModified('old', first)
  const knownIds = store.listSubTaskIds(taskDir)
  writeSubTask(taskDir, 'constructor', '{')
  setModified('constructor', first)
  store.recordNewSubTasks(taskDir, knownIds)
  writeSubTask(taskDir, 'constructor', { state: 'todo', createdAt: 1 })
  setModified('constructor', second)
  const recorded = fs.statSync(path.join(taskDir, 'state.json')).ino
  store.recordNewSubTasks(taskDir, knownIds)

  assert.deepEqual(times(), { old: [null, +first], constructor: [+first, +second] })
  assert.equal(fs.statSync(path.join(taskDir, 'state.json')).ino, recorded)
})

test('sub-task without a recorded creation time has none', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'constructor', { state: 'todo', createdAt: 1 })
  assert.equal(store.readTask(taskDir).subTasks[0].createdAt, null)
})

test('recovers tasks that were running when the app died', () => {
  const taskDir = createTask()
  store.updateState(taskDir, { status: 'running', replies: [{ subTaskId: 'a', status: 'sent' }] })
  store.recoverInterrupted(projectsDir)
  const { status, replies, stopReason } = store.readState(taskDir)
  assert.equal(status, 'interrupted')
  assert.equal(stopReason, 'crash')
  assert.equal(replies[0].status, 'queued')
})

test('returns tasks to resume: stopped by app quit or crash, not by the user', () => {
  const quit = createTask({ description: 'quit' })
  const crashed = createTask({ description: 'crashed' })
  const stoppedByUser = createTask({ description: 'stoppedByUser' })
  const legacy = createTask({ description: 'legacy' })
  store.updateState(quit, { status: 'running', stopReason: 'app-quit' })
  store.updateState(crashed, { status: 'running' })
  store.updateState(stoppedByUser, { status: 'interrupted', stopReason: 'user' })
  store.updateState(legacy, { status: 'interrupted' })
  const resumed = store.recoverInterrupted(projectsDir)
  assert.deepEqual(resumed.sort(), [quit, crashed].sort())
  assert.equal(store.readState(quit).stopReason, 'app-quit')
})

test('app that died before it restarted the agent resumes the task', () => {
  const taskDir = createTask()
  store.updateState(taskDir, { status: 'running', stopReason: 'restart', stoppedSubTasks: ['a'] })
  assert.deepEqual(store.recoverInterrupted(projectsDir), [taskDir])
  assert.deepEqual(store.readState(taskDir).stoppedSubTasks, ['a'])
})

test('app that died while a sub-task was being deleted resumes the task', () => {
  const taskDir = createTask()
  store.updateState(taskDir, { status: 'running', stopReason: 'sub-task-deletion' })
  assert.deepEqual(store.recoverInterrupted(projectsDir), [taskDir])
})

test('app start neither changes nor resumes a draft', () => {
  const taskDir = createTask({ draft: true })
  const draft = store.readState(taskDir)
  assert.deepEqual(store.recoverInterrupted(projectsDir), [])
  assert.deepEqual(store.readState(taskDir), draft)
})

test('creates a project without tasks and finds its spec', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  assert.equal(store.createProject(projectsDir, `${sourceDir}/`), projectDir)
  const project = () => store.listProjects(projectsDir)[0]
  assert.equal(project().path, fs.realpathSync(sourceDir))
  assert.deepEqual(project().tasks, [])
  assert.equal(project().spec, null)
  assert.equal(store.readSpec(projectDir), null)
  fs.writeFileSync(store.specOf(projectDir), JSON.stringify({ title: 'Spec', goal: 'Echo' }))
  assert.equal(project().spec, store.specOf(projectDir))
  assert.equal(store.readSpec(projectDir).format, 'json')
  assert.equal(store.readSpec(projectDir).spec.title, 'Spec')
  assert.throws(() => store.createProject(projectsDir, 'relative'), /absolute/)
})

test('recovers project specs that were running when the app died', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  store.updateState(projectDir, { specStatus: 'running' })
  store.recoverInterrupted(projectsDir)
  assert.equal(store.readState(projectDir).specStatus, 'interrupted')
})

test('deletes only the directory of the project', () => {
  fs.writeFileSync(path.join(sourceDir, 'main.go'), 'package main')
  const otherSource = path.join(path.dirname(sourceDir), 'source-other')
  fs.mkdirSync(otherSource)
  const taskDir = createTask({ attachments: [pasted('notes.txt', 'notes')] })
  fs.symlinkSync(sourceDir, path.join(taskDir, 'link-to-source'))
  const otherDir = store.createProject(projectsDir, otherSource)
  const projectDir = store.projectDirOf(taskDir)
  store.removeProject(projectsDir, projectDir)
  assert.ok(!fs.existsSync(projectDir))
  assert.equal(fs.readFileSync(path.join(sourceDir, 'main.go'), 'utf8'), 'package main')
  assert.deepEqual(store.listProjects(projectsDir).map(({ dir }) => dir), [otherDir])
})

test('deletes nothing but projects', () => {
  const taskDir = createTask()
  const projectDir = store.projectDirOf(taskDir)
  const withoutState = path.join(projectsDir, 'not-a-project')
  fs.mkdirSync(withoutState)
  fs.writeFileSync(path.join(projectsDir, 'state.json'), '{}')
  fs.writeFileSync(path.join(sourceDir, 'state.json'), '{}')
  const traversal = `${projectsDir}/../source`
  for (const directory of [projectsDir, `${projectDir}/..`, taskDir, withoutState, sourceDir, traversal, `${projectDir}-missing`]) {
    assert.throws(() => store.removeProject(projectsDir, directory), /Not a project directory/)
  }
  assert.ok([taskDir, withoutState, sourceDir].every((directory) => fs.existsSync(directory)))
})

test('keeps a project whose directory contains the sources of any project', () => {
  const taskDir = createTask()
  const projectDir = store.projectDirOf(taskDir)
  const worktree = path.join(taskDir, 'worktrees/a')
  fs.mkdirSync(worktree, { recursive: true })
  const worktreeProject = store.createProject(projectsDir, worktree)
  assert.throws(() => store.removeProject(projectsDir, projectDir), /contains the sources/)
  assert.ok(fs.existsSync(worktree))

  store.removeProject(projectsDir, worktreeProject)
  for (const source of ['', 'tasks', '..source']) {
    store.updateState(projectDir, { path: path.join(fs.realpathSync(projectDir), source) })
    assert.throws(() => store.removeProject(projectsDir, projectDir), /contains the sources/)
  }
  assert.ok(fs.existsSync(worktree))
})

test('deletes only the directory of the task', () => {
  fs.writeFileSync(path.join(sourceDir, 'main.go'), 'package main')
  const taskDir = createTask({ draft: true, attachments: [pasted('notes.txt', 'notes')] })
  fs.symlinkSync(sourceDir, path.join(taskDir, 'link-to-source'))
  const siblingDir = createTask({ description: 'Ping service' })
  store.removeTask(projectsDir, taskDir)
  assert.ok(!fs.existsSync(taskDir))
  assert.equal(fs.readFileSync(path.join(sourceDir, 'main.go'), 'utf8'), 'package main')
  const [project] = store.listProjects(projectsDir)
  assert.equal(project.dir, store.projectDirOf(taskDir))
  assert.deepEqual(project.tasks.map(({ dir }) => dir), [siblingDir])
})

test('deletes nothing but tasks', () => {
  const taskDir = createTask()
  const projectDir = store.projectDirOf(taskDir)
  const tasksDir = path.join(projectDir, 'tasks')
  const worktree = path.join(taskDir, 'worktrees/a')
  const withoutState = path.join(tasksDir, 'not-a-task')
  const outsideTasks = path.join(projectDir, 'other/a')
  const withoutProject = path.join(projectsDir, 'not-a-project/tasks/a')
  const outsideProjects = path.join(sourceDir, 'tasks/a')
  const directories = [worktree, withoutState, outsideTasks, withoutProject, outsideProjects]
  directories.forEach((directory) => fs.mkdirSync(directory, { recursive: true }))
  for (const directory of [projectsDir, tasksDir, sourceDir, worktree, outsideTasks, withoutProject, outsideProjects]) {
    fs.writeFileSync(path.join(directory, 'state.json'), '{}')
  }
  const invalid = [
    ...directories, projectsDir, projectDir, tasksDir, sourceDir, `${taskDir}/..`, `${projectsDir}/../source/tasks/a`, `${taskDir}-missing`,
  ]
  for (const directory of invalid) {
    assert.throws(() => store.removeTask(projectsDir, directory), /Not a task directory/)
  }
  assert.ok([taskDir, ...directories].every((directory) => fs.existsSync(directory)))
})

test('keeps a task whose directory contains the sources of any project', () => {
  const taskDir = createTask()
  const siblingDir = createTask({ description: 'Ping service' })
  const worktree = path.join(taskDir, 'worktrees/a')
  fs.mkdirSync(worktree, { recursive: true })
  const worktreeProject = store.createProject(projectsDir, worktree)
  assert.throws(() => store.removeTask(projectsDir, taskDir), /Cannot delete the task, .* contains the sources/)
  assert.ok(fs.existsSync(worktree))

  store.removeTask(projectsDir, siblingDir)
  store.removeProject(projectsDir, worktreeProject)
  store.removeTask(projectsDir, taskDir)
  assert.ok(!fs.existsSync(taskDir) && !fs.existsSync(siblingDir))
})

const subTaskFile = (taskDir, id) => path.join(taskDir, `sub-task-${id}.json`)
const readSubTaskFile = (taskDir, id) => JSON.parse(fs.readFileSync(subTaskFile(taskDir, id), 'utf8'))

function createWorktree(taskDir, id) {
  const worktree = path.join(taskDir, 'worktrees', id)
  fs.mkdirSync(worktree, { recursive: true })
  fs.writeFileSync(path.join(worktree, 'main.go'), 'package main')
  return worktree
}

test('sub-task has a worktree directory only while it exists', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'in_progress', worktree: '/elsewhere', worktreeDir: '/elsewhere', file: '/elsewhere' })
  const read = () => store.readTask(taskDir).subTasks[0]
  assert.equal(read().worktreeDir, null)
  assert.equal(read().file, subTaskFile(taskDir, 'a'))
  assert.equal(createWorktree(taskDir, 'a'), read().worktreeDir)
})

test('deletes only the file and the worktree of the sub-task', () => {
  const taskDir = createTask()
  fs.writeFileSync(path.join(sourceDir, 'main.go'), 'package main')
  writeSubTask(taskDir, 'a', { state: 'in_progress', worktree: sourceDir })
  writeSubTask(taskDir, 'b', { state: 'todo' })
  const [worktree, sibling] = ['a', 'b'].map((id) => createWorktree(taskDir, id))
  fs.symlinkSync(sourceDir, path.join(worktree, 'link-to-source'))
  store.removeSubTask(projectsDir, taskDir, 'a')
  assert.ok(!fs.existsSync(worktree) && !fs.existsSync(subTaskFile(taskDir, 'a')))
  assert.ok(fs.existsSync(path.join(sibling, 'main.go')) && fs.existsSync(path.join(sourceDir, 'main.go')))
  assert.deepEqual(store.readTask(taskDir).subTasks.map(({ id }) => id), ['b'])
  assert.deepEqual(store.readState(taskDir).deletedSubTasks, ['a'])
})

test('deleted sub-task is dropped from the dependencies of the others, which stay as they are otherwise', () => {
  const taskDir = createTask()
  const dependent = { title: 'B', state: 'clarify', dependsOn: ['a', 'c'], questions: ['Q1'], custom: { kept: true } }
  writeSubTask(taskDir, 'a', { state: 'todo' })
  writeSubTask(taskDir, 'b', dependent)
  writeSubTask(taskDir, 'c', { state: 'todo', dependsOn: 'a' })
  writeSubTask(taskDir, 'broken', '{')
  store.addReply(taskDir, { subTaskId: 'b', kind: 'answer', text: 'Yes' }, Date.now() + 1)
  store.updateState(taskDir, ({ replies }) => ({ replies: store.moveReplies(replies, 'queued', 'sent') }))
  const subTask = (id) => store.readTask(taskDir).subTasks.find((other) => other.id === id)
  const { updatedAt } = subTask('b')
  store.removeSubTask(projectsDir, taskDir, 'a')
  assert.deepEqual(readSubTaskFile(taskDir, 'b'), { ...dependent, dependsOn: ['c'] })
  assert.deepEqual(readSubTaskFile(taskDir, 'c'), { state: 'todo', dependsOn: 'a' })
  assert.ok(Math.abs(subTask('b').updatedAt - updatedAt) < 0.01)
  assert.equal(subTask('b').replyPending, true)
})

test('replies and the stop of a deleted sub-task are settled, those of the others stay', () => {
  const taskDir = createTask()
  for (const id of ['a', 'b']) {
    writeSubTask(taskDir, id, { state: 'todo' })
    store.addReply(taskDir, { subTaskId: id, kind: 'start' })
  }
  store.updateState(taskDir, { stoppedSubTasks: ['a', 'b'] })
  store.removeSubTask(projectsDir, taskDir, 'a')
  const { replies, stoppedSubTasks } = store.readState(taskDir)
  assert.deepEqual(replies.map(({ subTaskId, status }) => [subTaskId, status]), [['a', 'handled'], ['b', 'queued']])
  assert.deepEqual(stoppedSubTasks, ['b'])
})

test('deletes neither the only sub-task nor unknown ones', () => {
  const taskDir = createTask()
  writeSubTask(taskDir, 'a', { state: 'todo' })
  assert.throws(() => store.removeSubTask(projectsDir, taskDir, 'a'), /only sub-task .* delete the task instead/)
  writeSubTask(taskDir, 'b', { state: 'todo' })
  writeSubTask(taskDir, '..', { state: 'todo' })
  writeSubTask(taskDir, '.', { state: 'todo' })
  createWorktree(taskDir, 'c')
  for (const id of ['c', '', '.', '..', '../worktrees/c', undefined]) {
    assert.throws(() => store.removeSubTask(projectsDir, taskDir, id), /Unknown sub-task/)
  }
  assert.throws(() => store.removeSubTask(projectsDir, store.projectDirOf(taskDir), 'a'), /Not a task directory/)
  assert.throws(() => store.removeSubTask(projectsDir, sourceDir, 'a'), /Not a task directory/)
  assert.ok(fs.existsSync(path.join(taskDir, 'worktrees/c')))
  assert.deepEqual(store.readTask(taskDir).subTasks.map(({ id }) => id), ['a', 'b'])
  assert.equal(store.readState(taskDir).deletedSubTasks, undefined)
})

test('keeps a sub-task whose worktree contains the sources of any project', () => {
  const taskDir = createTask()
  for (const id of ['a', 'b']) writeSubTask(taskDir, id, { state: 'todo' })
  const worktree = createWorktree(taskDir, 'a')
  store.createProject(projectsDir, worktree)
  assert.throws(() => store.removeSubTask(projectsDir, taskDir, 'a'), /Cannot delete the sub-task, .* contains the sources/)
  assert.ok(fs.existsSync(worktree) && fs.existsSync(subTaskFile(taskDir, 'a')))
  writeSubTask(taskDir, 'c', { state: 'todo' })
  store.removeSubTask(projectsDir, taskDir, 'b')
  assert.ok(!fs.existsSync(subTaskFile(taskDir, 'b')))
})

test('reads a Markdown spec of a task from before spec.json, the JSON one wins', () => {
  const taskDir = createTask()
  fs.writeFileSync(path.join(taskDir, 'spec.md'), '# Old')
  assert.equal(store.existingSpecOf(taskDir), path.join(taskDir, 'spec.md'))
  assert.deepEqual(store.readSpec(taskDir), { format: 'md', text: '# Old' })

  fs.writeFileSync(store.specOf(taskDir), JSON.stringify({ title: 'New' }))
  assert.equal(store.existingSpecOf(taskDir), store.specOf(taskDir))
  assert.equal(store.readSpec(taskDir).spec.title, 'New')
})

test('a broken JSON spec is returned as text with the error', () => {
  const taskDir = createTask()
  fs.writeFileSync(store.specOf(taskDir), '{"title": ')
  const { format, error, text } = store.readSpec(taskDir)
  assert.equal(format, 'json')
  assert.match(error, /^Cannot read the spec/)
  assert.equal(text, '{"title": ')
})

test('every new task gets the current project spec attached first', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  assert.deepEqual(store.readState(createTask({ description: 'Before' })).attachments, [])
  fs.writeFileSync(store.specOf(projectDir), '{"title": "my-service"}')
  fs.writeFileSync(path.join(sourceDir, 'notes.txt'), 'notes')
  const taskDir = createTask({ draft: true, attachments: [{ name: 'notes.txt', path: path.join(sourceDir, 'notes.txt') }] })
  assert.deepEqual(store.readState(taskDir).attachments, ['project-spec.json', 'notes.txt'])
  assert.equal(fs.readFileSync(store.attachmentPath(taskDir, 'project-spec.json'), 'utf8'), '{"title": "my-service"}')
})

test('task snapshots keep project decisions without inheriting questions or defaults', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  const questions = ['open', 'assumed', 'answered', 'obsolete'].map((status, i) => ({ id: `Q${i + 1}`, status }))
  const spec = { goal: 'Send reports', questions }
  fs.writeFileSync(store.specOf(projectDir), JSON.stringify(spec))
  const copy = store.attachmentPath(createTask({}), 'project-spec.json')
  assert.deepEqual(JSON.parse(fs.readFileSync(copy, 'utf8')), { ...spec, questions: questions.slice(2) })
  assert.deepEqual(JSON.parse(fs.readFileSync(store.specOf(projectDir), 'utf8')), spec)
})

test('legacy task snapshots omit Unclear through the next section or end of file', () => {
  const projectDir = store.createProject(projectsDir, sourceDir)
  for (const tail of ['', '## Decisions\n- Q2: Daily']) {
    const text = '# Reports\n## Unclear\n### Blocking\n- Q1. When?\n' + tail
    fs.writeFileSync(path.join(projectDir, 'spec.md'), text)
    const task = createTask({ description: tail || 'First task' })
    assert.equal(fs.readFileSync(store.attachmentPath(task, 'project-spec.md'), 'utf8'), '# Reports\n' + tail)
  }
})

test('finished tasks with a spec are folded into the project spec once, oldest first', () => {
  const at = (minute) => new Date(`2026-01-02T03:0${minute}:00Z`)
  const finishedTask = (minute, spec = true) => {
    const taskDir = store.createTask(projectsDir, { description: `Task ${minute}`, sourceDir }, at(minute))
    writeSubTask(taskDir, 'a', { state: 'done' })
    if (spec) fs.writeFileSync(store.specOf(taskDir), '{}')
    return taskDir
  }
  const first = finishedTask(1)
  const second = finishedTask(2)
  finishedTask(3, false)
  const unfinished = store.createTask(projectsDir, { description: 'Task 4', sourceDir }, at(4))
  writeSubTask(unfinished, 'a', { state: 'done' })
  writeSubTask(unfinished, 'b', { state: 'todo' })
  const projectDir = store.projectDirOf(first)
  const toFold = () => store.readProject(projectDir).tasksToFold

  assert.deepEqual(toFold(), [
    { id: path.basename(first), spec: store.specOf(first) },
    { id: path.basename(second), spec: store.specOf(second) },
  ])
  store.recordFoldedTasks(projectDir, [path.basename(first)])
  store.recordFoldedTasks(projectDir, [path.basename(first)])
  assert.deepEqual(store.readState(projectDir).specTasks, [path.basename(first)])
  assert.deepEqual(toFold().map(({ id }) => id), [path.basename(second)])
})

test('legacy auto-merge settings and saved tasks preserve their review behavior', () => {
  const home = path.dirname(projectsDir)
  fs.writeFileSync(path.join(home, 'state.json'), JSON.stringify({ autoMerge: false }))
  assert.equal(store.readSettings(home).requireReview, true)
  for (const autoMerge of [true, false]) {
    const dir = createTask({ description: 'Review ' + autoMerge })
    store.updateState(dir, { requireReview: undefined, autoMerge, mergeComplete: true, branchFinalized: undefined })
    assert.equal(store.readTask(dir).requireReview, !autoMerge)
    assert.equal(store.readTask(dir).branchFinalized, true)
  }
})

test('drafts keep the review and feature branch options', () => {
  const dir = createTask({ draft: true, requireReview: true, featureBranch: true })
  store.implementDraft(dir)
  assert.equal(store.readTask(dir).requireReview, true)
  assert.equal(store.readTask(dir).featureBranch, true)
})

test('only accepts a single safe feature branch name from the agent', () => {
  const dir = createTask({})
  assert.equal(store.readFeatureBranchName(dir), null)
  for (const value of ['-option', 'feature/../echo', 'feature/a\nfeature/b', 'main', 'feature/with space']) {
    fs.writeFileSync(store.branchNameFile(dir), value)
    assert.equal(store.readFeatureBranchName(dir), null)
  }
  fs.writeFileSync(store.branchNameFile(dir), 'feature/add-echo\n')
  assert.equal(store.readFeatureBranchName(dir), 'feature/add-echo')
})
