!include "nsDialogs.nsh"
!include "LogicLib.nsh"

LangString MTE_TASKS_TITLE ${LANG_SIMPCHINESE} "选择附加任务"
LangString MTE_TASKS_SUBTITLE ${LANG_SIMPCHINESE} "您希望安装程序在安装 MTE(pre beta) 时执行哪些附加任务？"
LangString MTE_TASKS_INTRO ${LANG_SIMPCHINESE} "选择您希望执行的附加任务，然后继续安装。"
LangString MTE_TASK_ADD_PATH ${LANG_SIMPCHINESE} "将 mte-prebeta 命令添加到 PATH"
LangString MTE_TASK_CONTEXT_MENU ${LANG_SIMPCHINESE} "添加“通过 MTE(pre beta) 打开”到资源管理器右键菜单"
LangString MTE_TASK_FILE_ASSOC ${LANG_SIMPCHINESE} "将 MTE(pre beta) 注册为文件编辑器（下一步可勾选任意扩展名）"
LangString MTE_TASK_FILE_ASSOC_HINT ${LANG_SIMPCHINESE} "提示：勾选后可在下一页自由勾选扩展名或输入自定义扩展名；注册后可能导致 Windows 重新询问部分文件的打开方式。"
LangString MTE_ASSOC_TITLE ${LANG_SIMPCHINESE} "选择关联的文件扩展名"
LangString MTE_ASSOC_SUBTITLE ${LANG_SIMPCHINESE} "选择希望在“打开方式”中关联到 MTE(pre beta) 的文件扩展名。"
LangString MTE_ASSOC_INTRO ${LANG_SIMPCHINESE} "勾选需要关联的扩展名："
LangString MTE_ASSOC_SELECT_BASIC ${LANG_SIMPCHINESE} "常用文本"
LangString MTE_ASSOC_SELECT_ALL ${LANG_SIMPCHINESE} "全选"
LangString MTE_ASSOC_CLEAR_ALL ${LANG_SIMPCHINESE} "全不选"
LangString MTE_ASSOC_CUSTOM_LABEL ${LANG_SIMPCHINESE} "自定义其他扩展名（逗号或空格分隔，如 .mdx, .prisma）："

LangString MTE_TASKS_TITLE ${LANG_ENGLISH} "Select Additional Tasks"
LangString MTE_TASKS_SUBTITLE ${LANG_ENGLISH} "Which additional tasks should be performed while installing MTE(pre beta)?"
LangString MTE_TASKS_INTRO ${LANG_ENGLISH} "Select the additional tasks you would like Setup to perform, then continue."
LangString MTE_TASK_ADD_PATH ${LANG_ENGLISH} "Add mte-prebeta command to PATH"
LangString MTE_TASK_CONTEXT_MENU ${LANG_ENGLISH} "Add 'Open with MTE(pre beta)' to Explorer context menu"
LangString MTE_TASK_FILE_ASSOC ${LANG_ENGLISH} "Register MTE(pre beta) as a file editor (choose extensions on the next page)"
LangString MTE_TASK_FILE_ASSOC_HINT ${LANG_ENGLISH} "Note: On the next page you can pick any built-in or custom extensions. Registering file types may cause Windows to ask again how to open some files."
LangString MTE_ASSOC_TITLE ${LANG_ENGLISH} "Select File Extensions"
LangString MTE_ASSOC_SUBTITLE ${LANG_ENGLISH} "Choose which file extensions to register with MTE(pre beta)."
LangString MTE_ASSOC_INTRO ${LANG_ENGLISH} "Select extensions to associate:"
LangString MTE_ASSOC_SELECT_BASIC ${LANG_ENGLISH} "Basic"
LangString MTE_ASSOC_SELECT_ALL ${LANG_ENGLISH} "Select All"
LangString MTE_ASSOC_CLEAR_ALL ${LANG_ENGLISH} "Clear"
LangString MTE_ASSOC_CUSTOM_LABEL ${LANG_ENGLISH} "Custom extensions (comma or space separated, e.g. .mdx, .prisma):"

; All Windows extensions from mygo.json arranged in a 6x8 grid (300u x 140u dialog).
; Basic text & configuration extensions are checked by default.
!macro MTE_EXT_LIST op
  !insertmacro ${op} txt      0u   17u 49u ${BST_CHECKED}
  !insertmacro ${op} log      49u  17u 49u ${BST_CHECKED}
  !insertmacro ${op} md       98u  17u 49u ${BST_CHECKED}
  !insertmacro ${op} json     147u 17u 49u ${BST_CHECKED}
  !insertmacro ${op} jsonc    196u 17u 49u ${BST_CHECKED}
  !insertmacro ${op} markdown 245u 17u 55u ${BST_CHECKED}
  !insertmacro ${op} yaml     0u   28u 49u ${BST_CHECKED}
  !insertmacro ${op} yml      49u  28u 49u ${BST_CHECKED}
  !insertmacro ${op} toml     98u  28u 49u ${BST_CHECKED}
  !insertmacro ${op} ini      147u 28u 49u ${BST_CHECKED}
  !insertmacro ${op} cfg      196u 28u 49u ${BST_CHECKED}
  !insertmacro ${op} conf     245u 28u 55u ${BST_CHECKED}
  !insertmacro ${op} env      0u   39u 49u ${BST_CHECKED}
  !insertmacro ${op} csv      49u  39u 49u ${BST_CHECKED}
  !insertmacro ${op} html     98u  39u 49u ${BST_UNCHECKED}
  !insertmacro ${op} htm      147u 39u 49u ${BST_UNCHECKED}
  !insertmacro ${op} css      196u 39u 49u ${BST_UNCHECKED}
  !insertmacro ${op} scss     245u 39u 55u ${BST_UNCHECKED}
  !insertmacro ${op} less     0u   50u 49u ${BST_UNCHECKED}
  !insertmacro ${op} xml      49u  50u 49u ${BST_UNCHECKED}
  !insertmacro ${op} svg      98u  50u 49u ${BST_UNCHECKED}
  !insertmacro ${op} js       147u 50u 49u ${BST_UNCHECKED}
  !insertmacro ${op} mjs      196u 50u 49u ${BST_UNCHECKED}
  !insertmacro ${op} cjs      245u 50u 55u ${BST_UNCHECKED}
  !insertmacro ${op} ts       0u   61u 49u ${BST_UNCHECKED}
  !insertmacro ${op} tsx      49u  61u 49u ${BST_UNCHECKED}
  !insertmacro ${op} jsx      98u  61u 49u ${BST_UNCHECKED}
  !insertmacro ${op} vue      147u 61u 49u ${BST_UNCHECKED}
  !insertmacro ${op} svelte   196u 61u 49u ${BST_UNCHECKED}
  !insertmacro ${op} php      245u 61u 55u ${BST_UNCHECKED}
  !insertmacro ${op} go       0u   72u 49u ${BST_UNCHECKED}
  !insertmacro ${op} rs       49u  72u 49u ${BST_UNCHECKED}
  !insertmacro ${op} py       98u  72u 49u ${BST_UNCHECKED}
  !insertmacro ${op} rb       147u 72u 49u ${BST_UNCHECKED}
  !insertmacro ${op} java     196u 72u 49u ${BST_UNCHECKED}
  !insertmacro ${op} kt       245u 72u 55u ${BST_UNCHECKED}
  !insertmacro ${op} c        0u   83u 49u ${BST_UNCHECKED}
  !insertmacro ${op} h        49u  83u 49u ${BST_UNCHECKED}
  !insertmacro ${op} cpp      98u  83u 49u ${BST_UNCHECKED}
  !insertmacro ${op} hpp      147u 83u 49u ${BST_UNCHECKED}
  !insertmacro ${op} cc       196u 83u 49u ${BST_UNCHECKED}
  !insertmacro ${op} cs       245u 83u 55u ${BST_UNCHECKED}
  !insertmacro ${op} swift    0u   94u 49u ${BST_UNCHECKED}
  !insertmacro ${op} sh       49u  94u 49u ${BST_UNCHECKED}
  !insertmacro ${op} bash     98u  94u 49u ${BST_UNCHECKED}
  !insertmacro ${op} zsh      147u 94u 49u ${BST_UNCHECKED}
  !insertmacro ${op} sql      196u 94u 49u ${BST_UNCHECKED}
!macroend

!macro MTE_EXT_VAR ext x y w defaultState
  Var MteExtCtrl_${ext}
  Var MteExtState_${ext}
!macroend

!macro MTE_EXT_INIT_BASIC ext x y w defaultState
  StrCpy $MteExtState_${ext} "${defaultState}"
!macroend

!macro MTE_EXT_CREATE ext x y w defaultState
  ${NSD_CreateCheckbox} ${x} ${y} ${w} 10u ".${ext}"
  Pop $MteExtCtrl_${ext}
  ${NSD_SetState} $MteExtCtrl_${ext} $MteExtState_${ext}
  ${NSD_OnClick} $MteExtCtrl_${ext} MteSyncFileAssocChoices
!macroend

!macro MTE_EXT_SYNC ext x y w defaultState
  ${NSD_GetState} $MteExtCtrl_${ext} $MteExtState_${ext}
!macroend

!macro MTE_EXT_SET_BASIC ext x y w defaultState
  StrCpy $MteExtState_${ext} "${defaultState}"
  ${NSD_SetState} $MteExtCtrl_${ext} "${defaultState}"
!macroend

!macro MTE_EXT_SET_ALL ext x y w defaultState
  StrCpy $MteExtState_${ext} "${BST_CHECKED}"
  ${NSD_SetState} $MteExtCtrl_${ext} "${BST_CHECKED}"
!macroend

!macro MTE_EXT_CLEAR_ALL ext x y w defaultState
  StrCpy $MteExtState_${ext} "${BST_UNCHECKED}"
  ${NSD_SetState} $MteExtCtrl_${ext} "${BST_UNCHECKED}"
!macroend

!macro MTE_EXT_COLLECT ext x y w defaultState
  ${If} $MteExtState_${ext} == ${BST_CHECKED}
    ${If} $MteSelectedExtensions == ""
      StrCpy $MteSelectedExtensions "${ext}"
    ${Else}
      StrCpy $MteSelectedExtensions "$MteSelectedExtensions,${ext}"
    ${EndIf}
  ${EndIf}
!macroend

Var MteTasksDialog
Var MtePathCheckbox
Var MteContextMenuCheckbox
Var MteFileAssocCheckbox
Var MteInstallAddToPath
Var MteInstallContextMenu
Var MteInstallFileAssociations

Var MteAssocDialog
Var MteAssocBasicBtn
Var MteAssocAllBtn
Var MteAssocClearBtn
Var MteCustomExtInput
Var MteCustomExtensions
Var MteSelectedExtensions
!insertmacro MTE_EXT_LIST MTE_EXT_VAR

Function MteSyncTaskChoices
  Pop $0
  ${NSD_GetState} $MtePathCheckbox $MteInstallAddToPath
  ${NSD_GetState} $MteContextMenuCheckbox $MteInstallContextMenu
  ${NSD_GetState} $MteFileAssocCheckbox $MteInstallFileAssociations
FunctionEnd

Function MteSyncFileAssocChoices
  Pop $0
  !insertmacro MTE_EXT_LIST MTE_EXT_SYNC
FunctionEnd

Function MteSyncCustomExtensions
  Pop $0
  ${NSD_GetText} $MteCustomExtInput $MteCustomExtensions
FunctionEnd

Function MteAssocSelectBasic
  Pop $0
  !insertmacro MTE_EXT_LIST MTE_EXT_SET_BASIC
FunctionEnd

Function MteAssocSelectAll
  Pop $0
  !insertmacro MTE_EXT_LIST MTE_EXT_SET_ALL
FunctionEnd

Function MteAssocClearAll
  Pop $0
  !insertmacro MTE_EXT_LIST MTE_EXT_CLEAR_ALL
FunctionEnd

; Strip double quotes and backslashes so passing the user's extension list
; inside ExecWait quotes cannot break Windows command-line parsing.
Function MteStripUnsafeChars
  Exch $0
  Push $1
  Push $2
  Push $3
  StrCpy $1 ""
  StrCpy $2 0
  loop:
    StrCpy $3 $0 1 $2
    StrCmp $3 "" done
    StrCmp $3 '"' skip
    StrCmp $3 '\' skip
    StrCpy $1 "$1$3"
  skip:
    IntOp $2 $2 + 1
    Goto loop
  done:
  StrCpy $0 $1
  Pop $3
  Pop $2
  Pop $1
  Exch $0
FunctionEnd

!macro customInit
  StrCpy $MteInstallAddToPath "${BST_CHECKED}"
  StrCpy $MteInstallContextMenu "${BST_CHECKED}"
  StrCpy $MteInstallFileAssociations "${BST_UNCHECKED}"
  StrCpy $MteCustomExtensions ""
  !insertmacro MTE_EXT_LIST MTE_EXT_INIT_BASIC
!macroend

!macro customPage
  !insertmacro MUI_HEADER_TEXT "$(MTE_TASKS_TITLE)" "$(MTE_TASKS_SUBTITLE)"
  nsDialogs::Create 1018
  Pop $MteTasksDialog
  ${If} $MteTasksDialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 0 100% 18u "$(MTE_TASKS_INTRO)"
  Pop $0

  ${NSD_CreateCheckbox} 0 24u 100% 14u "$(MTE_TASK_ADD_PATH)"
  Pop $MtePathCheckbox
  ${NSD_SetState} $MtePathCheckbox $MteInstallAddToPath
  ${NSD_OnClick} $MtePathCheckbox MteSyncTaskChoices

  ${NSD_CreateCheckbox} 0 44u 100% 14u "$(MTE_TASK_CONTEXT_MENU)"
  Pop $MteContextMenuCheckbox
  ${NSD_SetState} $MteContextMenuCheckbox $MteInstallContextMenu
  ${NSD_OnClick} $MteContextMenuCheckbox MteSyncTaskChoices

  ${NSD_CreateCheckbox} 0 64u 100% 14u "$(MTE_TASK_FILE_ASSOC)"
  Pop $MteFileAssocCheckbox
  ${NSD_SetState} $MteFileAssocCheckbox $MteInstallFileAssociations
  ${NSD_OnClick} $MteFileAssocCheckbox MteSyncTaskChoices

  ${NSD_CreateLabel} 12u 80u 286u 36u "$(MTE_TASK_FILE_ASSOC_HINT)"
  Pop $0

  nsDialogs::Show
!macroend

!macro customPageLeave
  ${NSD_GetState} $MtePathCheckbox $MteInstallAddToPath
  ${NSD_GetState} $MteContextMenuCheckbox $MteInstallContextMenu
  ${NSD_GetState} $MteFileAssocCheckbox $MteInstallFileAssociations
!macroend

!macro customPage2
  ${If} $MteInstallFileAssociations != ${BST_CHECKED}
    Abort
  ${EndIf}

  !insertmacro MUI_HEADER_TEXT "$(MTE_ASSOC_TITLE)" "$(MTE_ASSOC_SUBTITLE)"
  nsDialogs::Create 1018
  Pop $MteAssocDialog
  ${If} $MteAssocDialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 2u 148u 12u "$(MTE_ASSOC_INTRO)"
  Pop $0

  ${NSD_CreateButton} 150u 0 50u 13u "$(MTE_ASSOC_SELECT_BASIC)"
  Pop $MteAssocBasicBtn
  ${NSD_OnClick} $MteAssocBasicBtn MteAssocSelectBasic

  ${NSD_CreateButton} 203u 0 46u 13u "$(MTE_ASSOC_SELECT_ALL)"
  Pop $MteAssocAllBtn
  ${NSD_OnClick} $MteAssocAllBtn MteAssocSelectAll

  ${NSD_CreateButton} 252u 0 48u 13u "$(MTE_ASSOC_CLEAR_ALL)"
  Pop $MteAssocClearBtn
  ${NSD_OnClick} $MteAssocClearBtn MteAssocClearAll

  !insertmacro MTE_EXT_LIST MTE_EXT_CREATE

  ${NSD_CreateLabel} 0 109u 100% 10u "$(MTE_ASSOC_CUSTOM_LABEL)"
  Pop $0

  ${NSD_CreateText} 0 121u 100% 13u "$MteCustomExtensions"
  Pop $MteCustomExtInput
  ${NSD_OnChange} $MteCustomExtInput MteSyncCustomExtensions

  nsDialogs::Show
!macroend

!macro customPage2Leave
  !insertmacro MTE_EXT_LIST MTE_EXT_SYNC
  ${NSD_GetText} $MteCustomExtInput $MteCustomExtensions
!macroend

; Built-in NSIS bulk registration is skipped in favor of registering only the
; extensions the user checked or entered on the extension picker page.
!macro customShouldRegisterFileAssociations skipLabel
  Goto ${skipLabel}
!macroend

!macro customInstall
  ${If} $MteInstallAddToPath == ${BST_CHECKED}
    ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-install-path'
  ${EndIf}
  ${If} $MteInstallContextMenu == ${BST_CHECKED}
    ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-install-context-menu'
  ${EndIf}
  ${If} $MteInstallFileAssociations == ${BST_CHECKED}
    StrCpy $MteSelectedExtensions ""
    !insertmacro MTE_EXT_LIST MTE_EXT_COLLECT
    ${If} $MteCustomExtensions != ""
      ${If} $MteSelectedExtensions == ""
        StrCpy $MteSelectedExtensions "$MteCustomExtensions"
      ${Else}
        StrCpy $MteSelectedExtensions "$MteSelectedExtensions,$MteCustomExtensions"
      ${EndIf}
    ${EndIf}
    Push $MteSelectedExtensions
    Call MteStripUnsafeChars
    Pop $MteSelectedExtensions
    ${If} $MteSelectedExtensions != ""
      ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-install-file-associations="$MteSelectedExtensions"'
    ${EndIf}
  ${EndIf}
!macroend

!macro customUnInstall
  ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-path'
  ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-context-menu'
  ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-file-associations'
!macroend
