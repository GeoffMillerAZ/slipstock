# Invariants

What must stay true. "Enforced by" names the test or check that stops a mistake today, and what it does not cover.
"Not enforced" means that only review does. A change that adds behavior adds its test and updates this table.
Numbers never change, because code and decisions refer to them. Test names are those of `go test ./...`, with their
folder.

| ID | Rule | Enforced by |
|---|---|---|
| I1 | A public project gets only what the kit lists under `public`, and nobody gets what matches `never`. Without a list a public project gets nothing. | `project`: `TestAPublicProjectOnlyGetsWhatTheKitOffers` (direct and indirect imports, parts, `never`, no list), `TestEmbeddingSomethingLicensedIsRefused`, `TestNeverAlsoCoversALicenseFile`, `TestTheOwnerOfARemoteKitCanCloseItAgain`. `kit`: `TestTheMainBranchDecidesForOldRevisionsAndOtherBranches`, `TestABranchCannotOpenWhatTheRemoteMainBranchKeepsClosed`, `TestMistakesInTheKitsSettingsAreErrors`. |
| I2 | Only the packages that are asked for, and what they need, are copied. | `project`: `TestGetCopiesAPackageAndWhatItNeeds` (the exact list of files), `TestTidyFollowsTheImports`. `kit`: `TestClosureCoversAllPlatformsAndLeavesOutWhatNoBuildUses`, `TestEmbeddedFilesFollowTheRulesOfGo`, `TestNativeSourceComesAlong`. |
| I3 | Turning a copy back gives the kit's bytes exactly. | Each copy is turned back while it is made, and refused when it differs (`render` in `project/rewrite.go`). `project`: `TestUnusualSourceFilesGoThereAndBack`. No test makes that refusal happen. |
| I4 | A local edit is never overwritten without a merge or a refusal that names it. | `project`: `TestEditsOnBothSidesAreMerged`, `TestAConflictChangesNothingUntilItIsAskedFor`, `TestTidyNeverRemovesAnEdit`, `TestFilesAddedByHandAreNeitherOverwrittenNorRemoved`. |
| I5 | A failed command leaves the project as it was. | `project`: `TestAFailureInTheMiddleIsUndone`, `TestAnInterruptedChangeIsUndone`, `TestAProgramThatIsKilledWhileItPutsThingsBack`. A power cut is not tested. |
| I6 | slipstock writes only inside the project, its own folders for settings and cache, and temporary folders. It writes to a kit's checkout only for `slipstock back -apply`. | Partly. `project`: `TestLinksAndNestedModulesInTheTargetAreRefused`, `TestALockCannotPointOutsideTheProject`, `TestFileNamesThatNotEverySystemHasAreRefused`, `TestBackRefusesToTouchUnfinishedWorkInTheKit`. No test shows that the other commands leave a kit's checkout untouched. |
| I7 | slipstock never runs code from a kit. | Not enforced. slipstock starts no program but Git. A test with a kit that carries a generator, a hook and Git settings is missing. |
| I8 | `verify` works offline and imports only the standard library. | `TestVerifyCanBeCopiedAndCalledFromATest` copies it into a project and tests it without the module proxy. `project`: `TestVerifyNeedsNoKit`. No test stops an import of a network package from the standard library. |
| I9 | The lock never says where a kit is. | `project`: `TestGetCopiesAPackageAndWhatItNeeds`, for a kit in a folder. The lock's format has no field for a place. |
| I10 | Exit 0 means it worked, 1 means it found a problem, 2 means it could not run. Answers go to stdout and notes to stderr. | Partly. `TestTheWholeLoop` and `TestWrongCallsExplainThemselves` cover the usual codes and that errors go to stderr. No test covers exit 1 of each command, or each note. |
| I11 | This repository shows no home folder, email address or session link. | `scripts/privacy-check.sh`, in `task check` and in continuous integration. `scripts/privacy-check-test.sh` plants each kind. |
| I12 | This repository names no private project. | Not enforced. A list of names to look for would itself reveal them. |
| I13 | A copy that was edited or added and has conflict marks never passes `verify` and never reaches a kit. | `verify`: `TestConflictMarksNeverPass`. `project`: `TestAConflictChangesNothingUntilItIsAskedFor`, `TestMarksThatStayAreSaidAgain`, and `TestTheWholeLoop` through the command. |
