

/****************************************************************************
**
** Copyright (C) 2014 UpdateNode UG (haftungsbeschränkt)
** Contact: code@updatenode.com
**
** This file is part of the UpdateNode Client.
**
** Commercial License Usage
** Licensees holding valid commercial UpdateNode license may use this file
** under the terms of the the Apache License, Version 2.0
** Full license description file: LICENSE.COM
**
** GNU General Public License Usage
** Alternatively, this file may be used under the terms of the GNU
** General Public License version 3.0 as published by the Free Software
** Foundation. Please review the following information to ensure the
** GNU General Public License version 3.0 requirements will be met:
** http://www.gnu.org/copyleft/gpl.html.
** Full license description file: LICENSE.GPL
**
****************************************************************************/

#include <winsock2.h>
#include <windows.h>

#include <nekobox/sys/windows/WinCommander.hpp>

#include <QSysInfo>
#include <QDir>

#include <shellapi.h>
#include <sddl.h>
#define MAX_KEY_LENGTH 255
#define MAX_VALUE_NAME 16383


/*!
Executes a command elevated specified by \apath , using paramters \aparameters.
\n
Parameter /aaWait decides if the function should return immediatelly after it's\n
execution or wait for the exit of the launched process
\n
Returns the return value of the executed command
*/

QString escapeSpecialCharacters(const QString &arg) {
    // Format argument for Windows CommandLineToArgvW (used by ShellExecuteEx).
    // Escape double quotes and double any backslashes immediately preceding a quote or end-of-arg.
    QString out;
    out.reserve(arg.size() + 4);
    int backslashes = 0;
    for (const QChar ch : arg) {
        if (ch == '\\') {
            backslashes++;
        } else if (ch == '"') {
            out.append(QString(backslashes * 2 + 1, '\\'));
            out.append('"');
            backslashes = 0;
        } else {
            if (backslashes > 0) {
                out.append(QString(backslashes, '\\'));
                backslashes = 0;
            }
            out.append(ch);
        }
    }
    if (backslashes > 0) {
        out.append(QString(backslashes * 2, '\\'));
    }
    return out;
}

uint WinCommander::runProcessElevated(const QString &path,
                                      const QStringList &parameters,
                                      const QString &workingDir,
                                      int nShow, bool aWait) {
    return runProcess(path, parameters, workingDir, nShow, aWait, true);
}
uint WinCommander::runProcess(const QString &path,
                                          const QStringList &parameters,
                                          const QString &workingDir,
                                int nShow, bool aWait, bool elevated) {
    uint result = 0;

    QString params;
    HWND hwnd = NULL;
    LPCTSTR pszPath = (LPCTSTR)path.utf16();
    foreach(QString item, parameters)
        params += "\"" + escapeSpecialCharacters(item) + "\" ";

    LPCTSTR pszParameters = (LPCTSTR)params.utf16();
    QString dir;
    if (workingDir.size() == 0)
        dir = QDir::toNativeSeparators(QDir::currentPath());
    else
        dir = QDir::toNativeSeparators(workingDir);
    LPCTSTR pszDirectory = (LPCTSTR)dir.utf16();

    SHELLEXECUTEINFO shex;
    DWORD dwCode  =   0;

    ZeroMemory(&shex, sizeof(shex));

    shex.cbSize       = sizeof(shex);
    shex.fMask        = SEE_MASK_NOCLOSEPROCESS;
    shex.hwnd         = hwnd;
    shex.lpVerb       = elevated ? TEXT("runas") : TEXT("open");
    shex.lpFile       = pszPath;
    shex.lpParameters = pszParameters;
    shex.lpDirectory  = pszDirectory;
    // https://docs.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-showwindow
    shex.nShow        = nShow;

    ShellExecuteEx(&shex);
    if (shex.hProcess)
    {
        if(aWait)
        {
            WaitForSingleObject(shex.hProcess, INFINITE );
            GetExitCodeProcess(shex.hProcess, &dwCode);
        }
        CloseHandle (shex.hProcess) ;
    }
    else
        return -1;

    result = (uint)dwCode;
    return result;
}
