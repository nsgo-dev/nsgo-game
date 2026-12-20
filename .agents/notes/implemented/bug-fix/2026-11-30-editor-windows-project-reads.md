# Agent Note: keep the editor's background readers from locking project files on Windows

Status: implemented

## Problem

On Windows, `pkg/editor` tests that move files failed on a different test each run of main, with `refs: renameat materials/rock.material.yaml materials/stone.material.yaml: The process cannot access the file because it is being used by another process` (`TestMoveFileUndoIsExact`, `TestMoveFileUndoFailsWhenBlocked`, `TestMoveFileUpdatesSceneProbesAndSkyHDR`) and `renameat levels scenes: Access is denied` (a directory move's undo), and `TestInstallPackTurnsItsPluginsOn` failed the same way.

The reader holding the file was the editor itself. `OpenProject`, every edit (80 ms later) and every save start the background problem check, which walks and reads the whole project through `os.DirFS` on its own goroutine; with a UI attached, the disk watcher also reads the open files and walks the project tree every 250 ms. Go's `os.Open` on Windows (`syscall.Open`) shares read and write access but not delete access, and while such a handle is open Windows refuses to rename the file, to rename another file over it (every atomic save, `writeFileAtomic`, `refs.writeAtomic`, `SaveProject`), or to delete it. Separately, NTFS refuses to rename a directory while a file below it is open (`Access is denied`, the directory-move failure above), and sharing delete access on the file is not documented to lift that. `os.Root` opens with `FILE_SHARE_DELETE`, which is why the renames themselves (in `refs.Plan.Apply`) never needed it; the readers did.

## Decision

Two layers, each covering what the other cannot:

- The background readers open files and directories with `FILE_SHARE_DELETE` through `openShared` on Windows. The problem check and disk watcher read through the shared filesystem. A file they hold open can be renamed, deleted, or replaced through `os.Root`. Windows' `Root.Rename` uses `FILE_RENAME_POSIX_SEMANTICS`, which supports replacing an open target that shares delete access. `internal/atomicfile`, which the editor's `writeFileAtomic` and every other project writer use, replaces files through this operation and retains the bounded retries for other readers that do not share delete access.
- Operations that rename or remove directories hold the readers off first. `holdProjectReads` cancels a problem check scheduled or in flight (its `context` reaches the file system through `cancelFS`, so a cancelled check fails at its next open instead of reading the rest of the project) and write-locks `Editor.projectReads`, which the check and every disk-watcher scan read-lock while they read. It returns once every reader has closed what it had open; a check or scan that starts meanwhile waits, and release starts the cancelled check again. `moveFileCmd`'s do and undo (so `MoveFile`, its undo and its redo) and `applyPackChange` (`InstallPack`, `RemovePack`) hold it around their writes.

A superseded check's context is cancelled too, so it stops reading at its next file rather than walking the project for results the generation check would discard.

The retry in `pkg/tooling/refs` (PR #2596) stays: it covers readers outside the editor, such as an antivirus scanner or the user's own tools.

## Alternatives considered

- Only retry at the operation boundary (#2596's two-second rename retry, or the same around saves and removes). It works when the reader lets go in time, which is the timing luck the failing tests already depended on; a project-wide check can hold one directory or another for longer than any fixed wait, and every save and remove call site (dozens of `writeFileAtomic` callers alone) would need it.
- Only share delete access. It fixes file renames, saves and deletes, but not directory moves: the `Access is denied` failure came from renaming a directory with a file below it open.
- Only serialize, by holding the readers off around every disk write. Saves alone are dozens of `writeFileAtomic` call sites; missing one brings the failure back, and holding saves would block the editor's goroutine for a whole check on every save.
- Read the project through `os.Root.FS()`, which already opens with `FILE_SHARE_DELETE` on Windows. It refuses symlinks that lead out of the project, which `os.DirFS` and `game check` follow, so the Problems panel would disagree with `game check` on such projects.

## Consequences

- Moving or removing a directory waits for the check's current file and for a disk-watcher scan in flight, at most one tree walk, then runs without any editor reader inside the project.
- `problemState.checkFn` (internal tests) takes the check's context; a test that blocks in it must return once the context is done, or a hold waits for it.
- Background readers elsewhere in the editor (thumbnails, asset previews, build and export steps) still use `os.Open`. They read one file briefly and are not project-wide, so they are left as they are; a new long-lived or project-wide reader goes through `openShared` or `sharedDirFS` and read-locks `projectReads`.
- `TestMoveFileWaitsForTheProblemCheckToLetGoOfTheProject` holds a file open from the check and fails on every platform, without timing, when a move renames it before the check has closed it; `TestOpenSharedLetsTheFileBeRenamedReplacedAndDeleted` and `TestOpenSharedLetsTheDirectoryBeRenamed` check the share mode on Windows.
