#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/stat.h>
#include <grp.h>
#include <limits.h>

int main(int argc, char *argv[]) {
    char proc_path[PATH_MAX];
    char exe_path[PATH_MAX];
    struct stat st;
    struct group *grp;

    // Get the path to the parent process's executable
    snprintf(proc_path, sizeof(proc_path), "/proc/%d/exe", getppid());

    // realpath() resolves the symlink
    if (realpath(proc_path, exe_path) == NULL) {
        printf("realpath not called \n");
        printf("%s\n", proc_path);
        return 1;
    }

    // Get file status to find the Group ID (GID)
    if (stat(exe_path, &st) != 0) {
        printf("status not found \n");
        return 1;
    }

    // Look up the group name from the GID
    grp = getgrgid(st.st_gid);
    if (grp == NULL) {
        printf("group not found \n");
        return 1;
    }

    if (strcmp(grp->gr_name, "sing-box") != 0){
        printf("sing-box != %s", grp->gr_name);
        return 1;
    }

    {
        const char *resolvectl_path = NULL;
        if (access("/usr/bin/resolvectl", X_OK) == 0) {
            resolvectl_path = "/usr/bin/resolvectl";
        } else if (access("/bin/resolvectl", X_OK) == 0) {
            resolvectl_path = "/bin/resolvectl";
        } else {
            fprintf(stderr, "resolvectl binary not found in /usr/bin or /bin\n");
            return 1;
        }

        // Prepare arguments for resolvectl (skipping the current program name)
        char **args = malloc((argc + 1) * sizeof(char *));
        if (args == NULL) {
            perror("malloc");
            return 1;
        }
        args[0] = (char *)resolvectl_path;
        for (int i = 1; i < argc; i++) {
            args[i] = argv[i];
        }
        args[argc] = NULL;

        char *clean_env[] = { "PATH=/usr/sbin:/usr/bin:/sbin:/bin", NULL };
        execve(resolvectl_path, args, clean_env);

        // execve only returns if it fails
        perror("execve");
        free(args);
        return 1;
    }
}
