import * as vscode from 'vscode';

export interface GitExtension {
    getAPI(version: number): API;
}

export interface API {
    repositories: Repository[];
}

export interface Repository {
    rootUri: vscode.Uri;
    state: RepositoryState;
    inputBox: InputBox;
    diffIndexWithHEAD(path: string): Promise<string>;
}


export interface RepositoryState {
    indexChanges: Change[];
}

export interface Change {
    uri: vscode.Uri;
}

export interface InputBox {
    value: string;
}
